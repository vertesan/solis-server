package gvg

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/live"
	"github.com/vertesan/solis-server/internal/makino/salary"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/mcontext"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"math"
)

func (*GvgServer) Start(ctx context.Context, r *papi.GvgStartRequest) (*papi.GvgStartResponse, error) {
	if r.GetOpponentId() == "" || r.GetDeckNumber() <= 0 {
		return nil, viber.InvalidArgumentf("opponent and deck are required")
	}
	ctx, err := mcontext.WithLiveRequestVariant(ctx, "gvg")
	if err != nil {
		return nil, err
	}
	seed, now, _ := mcontext.GetLiveRequest(ctx)
	suid := viber.GetSuid(ctx).String()
	var response *papi.GvgStartResponse
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if _, err := opuser.LockUserQuestStart(ctx, suid); err != nil {
			return nil, err
		}
		e, err := activeEncounter(ctx, suid, r.GetGvgSeasonId(), r.GetMatchNumber(), now)
		if err != nil {
			return nil, err
		}
		row := e.state
		day := e.match.Round - 1
		updated := new(papi.UpdatedData)
		if err := payChallenge(ctx, suid, r.ChallengeConsumptionType, row.Challenged[day], e.season.Info().ChallengeItemId, updated); err != nil {
			return nil, err
		}
		other, err := e.findOpponent(ctx, r.OpponentId)
		if err != nil {
			return nil, err
		}
		formation, err := viber.LoadLiveFormation(ctx, suid, r.DeckNumber)
		if err != nil {
			return nil, err
		}
		quest := viber.BattleQuest(union.Catalog().GvgQuest)
		input, err := viber.PreparePlayerBattle(ctx, quest, seed, suid, formation, other.suid, other.formation)
		if err != nil {
			return nil, err
		}
		battle, err := live.Simulate(ctx, input)
		if err != nil {
			var unsupported *live.UnsupportedError
			if errors.As(err, &unsupported) {
				return nil, status.Error(codes.Unimplemented, unsupported.Error())
			}
			return nil, err
		}
		if len(battle.UserInfos) != 2 || battle.UserInfos[0].GetUserResult() == nil {
			return nil, viber.FailedPreconditionf("union battle returned incomplete results")
		}
		score := battle.UserInfos[0].UserResult.Score
		if score < 0 {
			return nil, viber.FailedPreconditionf("invalid live score")
		}
		battle.DetailLogId = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("gvg:%s:%d:%016x", suid, now.UnixNano(), seed))).String()
		point := score / 1000
		if battle.Cleared {
			point *= 3
		}
		prev := row.Points[day]
		delta := max(int64(0), point-prev)
		if row.TotalPoint > math.MaxInt64-delta {
			return nil, viber.FailedPreconditionf("season total overflows")
		}
		if row.Attempts[day] == math.MaxInt64 {
			return nil, viber.FailedPreconditionf("union challenge count overflow")
		}
		row.Attempts[day]++
		row.DeckNumber = r.DeckNumber
		row.Settled = false
		row.Ranked = true
		response = &papi.GvgStartResponse{Result: battle, Point: point, AddPoint: delta, TotalPoint: row.TotalPoint + delta, CommonResponse: viber.NewCommonResponse(updated)}
		reward := new(papi.QuestReward)
		if err := viber.GrantLiveMastery(ctx, suid, quest.MusicId, viber.LiveResultCharacterIDs(input, battle), 1, reward, updated); err != nil {
			return nil, err
		}
		response.MusicMasteryRewards = reward.MusicMasteryRewards
		grant := func(id string) ([]*ptransaction.RewardResult, error) {
			resources, err := viber.ResolveRewardResources(ctx, id, 1)
			if err != nil {
				return nil, err
			}
			var out []*ptransaction.RewardResult
			for _, resource := range resources {
				res, err := viber.GrantExchangeRewards(ctx, suid, resource, updated)
				if err != nil {
					return nil, err
				}
				out = append(out, res...)
			}
			return out, nil
		}
		if !row.Challenged[day] {
			response.ChallengeRewards, err = grant(e.season.Info().ChallengeRewardId)
			if err != nil {
				return nil, err
			}
			row.Challenged[day] = true
		}
		if battle.Cleared {
			if !row.Won[day] {
				response.WinRewards, err = grant(e.season.Info().WinRewardId)
				if err != nil {
					return nil, err
				}
				row.Won[day] = true
			}
			missions, err := viber.AdvanceUserMissions(ctx, suid, penum.MissionType_MissionType_QuestGvgClearCount, 1)
			if err != nil {
				return nil, err
			}
			updated.Missions = append(updated.Missions, missions...)
		}
		if delta > 0 || row.Ranking == nil {
			u := battle.UserInfos[0]
			info := &papi.LiveRankingInfo{UserId: u.UserId, Name: e.user.Name, ManagerLevel: e.user.ManagerLevel, EmblemId: e.user.EmblemId, DeckName: formation.Name}
			for _, c := range u.UserDeck.Cards {
				info.CardInfos = append(info.CardInfos, &papi.LiveCardInfo{Position: c.Index, CardId: c.CardId, Level: c.Level, Rarity: c.Rarity, EvolutionLevel: c.EvolutionLevel})
			}
			row.Ranking = info
		}
		if delta > 0 {
			weighted, add, err := addMatchBest(ctx, e, suid, prev, point)
			if err != nil {
				return nil, err
			}
			response.GuildPoint = weighted
			response.AddGuildPoint = add
			row.TotalPoint += delta
			row.Points[day] = point
			if err := salary.RecordGvgPoint(ctx, suid, now, point); err != nil {
				return nil, err
			}
		}
		if err := opuser.SaveGvgSeason(ctx, row); err != nil {
			return nil, err
		}
		if delta > 0 {
			response.Rank, _, err = opuser.GvgRank(ctx, row)
			if err != nil {
				return nil, err
			}
		}
		profiles, err := viber.LoadBattleProfiles(ctx, []string{suid, other.suid})
		if err != nil {
			return nil, err
		}
		response.Profile, response.OpponentProfile = profiles[suid], profiles[other.suid]
		return nil, nil
	})
	if errors.Is(err, viber.ErrExchangeInsufficientResource) {
		return nil, status.Error(codes.ResourceExhausted, "insufficient union challenge currency")
	}
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}

func payChallenge(ctx context.Context, suid string, kind penum.GvgChallengeConsumptionType, played bool, item string, updated *papi.UpdatedData) error {
	switch kind {
	case penum.GvgChallengeConsumptionType_GvgChallengeConsumptionType_Free:
		if played {
			return viber.FailedPreconditionf("daily free challenge already used")
		}
		return nil
	case penum.GvgChallengeConsumptionType_GvgChallengeConsumptionType_Item:
		if !played {
			return viber.FailedPreconditionf("use the free challenge first")
		}
		_, err := viber.ConsumeExchangeItemStacks(ctx, suid, item, 1, updated)
		return err
	case penum.GvgChallengeConsumptionType_GvgChallengeConsumptionType_Stone:
		if !played {
			return viber.FailedPreconditionf("use the free challenge first")
		}
		id, err := config.GetGameSettingId()
		if err != nil {
			return err
		}
		s, err := opmaster.FindSetting(ctx, id)
		if err != nil {
			return err
		}
		_, err = viber.ConsumeExchangeBalance(ctx, suid, penum.ResourceType_ResourceType_Stone, int64(s.GvgChallengeStoneAmount), updated)
		return err
	default:
		return viber.InvalidArgumentf("invalid union challenge consumption")
	}
}

// Persist only improvements. Both sides of a match share fixed weights, taken
// when its first score is posted. Subsequent challenges do not recount members.
func addMatchBest(ctx context.Context, e *encounter, suid string, before, after int64) (int64, int64, error) {
	key := union.MatchKey(e.season.Number, e.user.DivisionId, e.match)
	scoreKey := union.ScoreKey(key, suid)
	docs, err := opsolis.FindGvgMatches(ctx, []string{key, scoreKey})
	if err != nil {
		return 0, 0, err
	}
	weights := docs[key]
	if weights == nil {
		since := e.season.Start + int64(e.match.Round-1)*union.Day - 7*union.Day
		a, err := opuser.ActiveGuildMemberCount(ctx, e.user.DivisionId, e.match.A, since)
		if err != nil {
			return 0, 0, err
		}
		b, err := opuser.ActiveGuildMemberCount(ctx, e.user.DivisionId, e.match.B, since)
		if err != nil {
			return 0, 0, err
		}
		weights = &smodel.GvgMatch{ID: key}
		// Counts approximate the official active-login-based handicap. Bound the
		// smaller side's extra weight to 1000 permil and lock it for the day.
		denom := max(1, a, b)
		weights.WeightA = max(0, b-a) * 1000 / denom
		weights.WeightB = max(0, a-b) * 1000 / denom
		if err := opsolis.SaveGvgMatch(ctx, weights); err != nil {
			return 0, 0, err
		}
	}
	d := docs[scoreKey]
	if d == nil {
		d = &smodel.GvgMatch{ID: scoreKey}
	}
	total, weight := &d.ScoreA, weights.WeightA
	if e.match.B == e.user.GuildId {
		total, weight = &d.ScoreB, weights.WeightB
	}
	mvp, mvpID := &d.MVPA, &d.MvpSuidA
	if e.match.B == e.user.GuildId {
		mvp, mvpID = &d.MVPB, &d.MvpSuidB
	}
	if *mvp == nil || after > (*mvp).Point || after == (*mvp).Point && suid < *mvpID {
		*mvpID = suid
		*mvp = &papi.GuildGvgMatchRankInfo{Point: after, Rank: 1}
	}
	weighted := func(n int64) int64 { return n + (n/1000)*weight + (n%1000)*weight/1000 }
	value := weighted(after)
	delta := value - weighted(before)
	if *total > math.MaxInt64-delta {
		return 0, 0, viber.FailedPreconditionf("union total overflows")
	}
	*total += delta
	return value, delta, opsolis.SaveGvgMatch(ctx, d)
}
