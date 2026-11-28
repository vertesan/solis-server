package league

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/makino/live"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func settledThrough(now int64) int64 {
	day := competition.Day(now)
	if now < day+15*hour {
		return day - competition.DayMillis
	}
	return day
}

// Run resolves a bounded queue outside gameplay requests. Each checked-in
// manager has independent results and at most six lives on a day. Retries
// use the same seed and commit scores, replays and acknowledgement together.
func Run(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		now := time.Now().UnixMilli()
		jobs, err := opuser.PendingLeagueDays(ctx, settledThrough(now))
		if err != nil && ctx.Err() == nil {
			zap.L().Error("load pending league days", zap.Error(err))
		}
		var work errgroup.Group
		work.SetLimit(2)
		for _, job := range jobs {
			if ctx.Err() != nil {
				break
			}
			work.Go(func() error {
				claimed, err := opuser.ClaimLeagueDay(ctx, job.ID, now)
				if err == nil && claimed {
					err = SettleDay(ctx, job.Season, job.SUID, job.Date, now)
				}
				if err != nil && ctx.Err() == nil {
					zap.L().Warn("league settlement deferred", zap.String("day", job.ID), zap.Error(err))
					if claimed {
						_ = opuser.DeferLeagueDay(ctx, job.ID, time.Now().Add(time.Minute).UnixMilli())
					}
				}
				return nil
			})
		}
		_ = work.Wait()

		delay := time.Minute
		if len(jobs) == 16 {
			delay = time.Second
		}
		timer.Reset(delay)
	}
}
func unavailable(err error) bool {
	return errors.Is(err, mongo.ErrNoDocuments) || status.Code(err) == codes.NotFound || status.Code(err) == codes.InvalidArgument || status.Code(err) == codes.FailedPrecondition || status.Code(err) == codes.Unimplemented
}
func SettleDay(ctx context.Context, season, suid string, date, now int64) error {
	if date > settledThrough(now) {
		return nil
	}
	return transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		day, err := opuser.FindLeagueDay(ctx, season, suid, date)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !day.Ready || day.Settled {
			return nil, nil
		}
		member, err := opuser.FindLeagueSeason(ctx, season, suid)
		if errors.Is(err, mongo.ErrNoDocuments) {
			// A restored or partially deleted snapshot may outlive its member.
			// Retain the diagnostic lineup without re-creating the account or
			// leaving the entire cohort's season rewards waiting on an orphan.
			day.InvalidLineup = true
			day.Ready = false
			day.Settled = true
			return nil, opuser.SaveLeagueDay(ctx, day)
		}
		if err != nil {
			return nil, err
		}
		opponents, err := opuser.FindLeagueOpponents(ctx, day)
		if err != nil {
			return nil, err
		}
		stages := competition.League(date)
		var wins, losses int32
		var mvp string
		var topScore int64
		own := [2][]*ptransaction.UserDeckPosition{day.DeckA, day.DeckB}
		quests := [2]*pmaster.Quest{viber.BattleQuest(stages.DeckABattleQuestInfo), viber.BattleQuest(stages.DeckBBattleQuestInfo)}
		var prepared [2]*live.Input
		if len(opponents) > 0 {
			for i, q := range quests {
				prepared[i], err = viber.PrepareBattleSide(ctx, q, suid, &viber.LiveFormation{Positions: own[i]})
				// If the enrolled user discarded an equipped item, this lineup
				// cannot run. Preserve a zero-result day instead of retrying forever.
				if unavailable(err) {
					day.InvalidLineup = true
					opponents = nil
					break
				}
				if err != nil {
					return nil, err
				}
			}
		}
		for _, opponent := range opponents {
			if _, err := opuser.GetUserAuthByServerId(ctx, opponent.SUID); errors.Is(err, mongo.ErrNoDocuments) {
				continue
			} else if err != nil {
				return nil, err
			}
			var results [2]*papi.LiveResult
			other := [2][]*ptransaction.UserDeckPosition{opponent.DeckA, opponent.DeckB}
			for i, q := range quests {
				seed := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d", day.ID, opponent.SUID, i)))
				otherSide, err := viber.PrepareBattleSide(ctx, q, opponent.SUID, &viber.LiveFormation{Positions: other[i]})
				if unavailable(err) {
					break
				}
				if err != nil {
					return nil, err
				}
				input, err := viber.JoinBattleSides(prepared[i], otherSide, binary.BigEndian.Uint64(seed[:8]))
				if unavailable(err) {
					break
				}
				if err != nil {
					return nil, err
				}
				results[i], err = live.Simulate(ctx, input)
				if err != nil {
					// Simulation has no I/O; a non-cancellation error is deterministic
					// for these two frozen decks. Continue other eligible opponents.
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					zap.L().Warn("league lineup cannot be simulated", zap.String("day", day.ID), zap.Error(err))
					break
				}
			}
			if results[0] == nil || results[1] == nil {
				day.UnavailableMatches++
				continue
			}
			battle := &papi.LeagueBattleResultInfo{OpponentUserId: opponent.PublicID, OpponentUserName: opponent.Name, OpponentDeckACards: opponent.CardsA, OpponentDeckBCards: opponent.CardsB,
				DeckASelfScore: results[0].UserInfos[0].UserResult.Score, DeckAOpponentScore: results[0].UserInfos[1].UserResult.Score, DeckBSelfScore: results[1].UserInfos[0].UserResult.Score, DeckBOpponentScore: results[1].UserInfos[1].UserResult.Score}
			for i, result := range results {
				if result.Cleared {
					wins++
				} else {
					losses++
				}
				if err := opuser.SaveLeagueReplay(ctx, day, opponent.SUID, penum.LeagueDeckType(i+1), result); err != nil {
					return nil, err
				}
				best, score, err := updateCardStats(ctx, member, result)
				if err != nil {
					return nil, err
				}
				if score > topScore {
					topScore, mvp = score, best
				}
			}
			day.Battles = append(day.Battles, battle)
			day.OpponentSUIDs = append(day.OpponentSUIDs, opponent.SUID)
		}
		// New opponent-indexed replays must serialize against account deletion.
		// Acquire fences at the end to keep their write locks short.
		if len(day.OpponentSUIDs) > 0 {
			participants := append([]string{suid}, day.OpponentSUIDs...)
			if err := opuser.LockSocialAccounts(ctx, participants...); err != nil {
				return nil, err
			}
		}
		member.LatestResultDate = max(member.LatestResultDate, day.Date)
		member.Point += int64(wins) * 100
		member.Wins += wins
		member.Losses += losses
		if err := opuser.SaveLeagueSeason(ctx, member); err != nil {
			return nil, err
		}
		rank, err := opuser.LeagueRank(ctx, member)
		if err != nil {
			return nil, err
		}
		day.Settled = true
		day.Result = &papi.LeagueDailyResultInfo{
			Date:      date,
			Rank:      rank,
			Point:     member.Point,
			WinCount:  wins,
			LoseCount: losses,
			MvpCardId: mvp,
			Headline:  fmt.Sprintf("%d勝%d敗", wins, losses),
		}
		return nil, opuser.SaveLeagueDay(ctx, day)
	})
}
func updateCardStats(ctx context.Context, m *umodel.LeagueSeason, result *papi.LiveResult) (string, int64, error) {
	user := result.UserInfos[0]
	scores := map[string]int64{}
	var best string
	var highest int64
	for _, r := range user.UserResult.CardResults {
		scores[r.CardId] = r.TotalScore
		if best == "" || r.TotalScore > highest {
			best, highest = r.CardId, r.TotalScore
		}
	}
	hits, attempts := map[int32]int32{}, map[int32]int32{}
	for _, chart := range result.Charts {
		s := chart.ActivatedSkill
		if s == nil {
			continue
		}
		if s.CardIndex > 0 && s.CardIndex <= 5 {
			attempts[s.CardIndex]++
			if s.Activated {
				hits[s.CardIndex]++
			}
		}
		for _, f := range s.Failures {
			if f.CardIndex != s.CardIndex && f.CardIndex > 0 && f.CardIndex <= 5 {
				attempts[f.CardIndex]++
			}
		}
	}
	for _, card := range user.UserDeck.Cards {
		r, err := opuser.FindLeagueCard(ctx, m.Season, m.SUID, card.CardId)
		if errors.Is(err, mongo.ErrNoDocuments) {
			r = &umodel.LeagueCardStat{
				ID:        m.ID + "/" + card.CardId,
				Season:    m.Season,
				SUID:      m.SUID,
				PublicID:  m.PublicID,
				Division:  m.Division,
				Name:      m.Name,
				Emblem:    m.Emblem,
				ExpiresAt: m.ExpiresAt,
				CardID:    card.CardId,
			}
		} else if err != nil {
			return "", 0, err
		}
		r.Card = &papi.LeagueCardInfo{CardId: card.CardId, Rarity: card.Rarity, Level: card.Level, EvolutionLevel: card.EvolutionLevel}
		r.Joins++
		r.Highest = max(r.Highest, scores[card.CardId])
		r.Attempts += attempts[card.Index]
		r.Successes += hits[card.Index]
		if r.Attempts > 0 {
			r.Rate = int32(int64(r.Successes) * 1000 / int64(r.Attempts))
		}
		if card.CardId == best {
			r.MVP++
		}
		if err := opuser.SaveLeagueCard(ctx, r); err != nil {
			return "", 0, err
		}
	}
	return best, highest, nil
}
