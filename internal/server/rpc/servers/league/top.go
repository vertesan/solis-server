package league

import (
	"context"
	"errors"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) Top(ctx context.Context, _ *papi.Empty) (*papi.LeagueTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	now := time.Now().UnixMilli()
	season := competition.League(now)
	var resp *papi.LeagueTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_League); err != nil {
			return nil, err
		}
		decks, err := opuser.LeaguePositions(ctx, suid, season.Id)
		if err != nil {
			return nil, err
		}
		var infos []*papi.LeagueDeckInfo
		for i, d := range decks {
			infos = append(infos, &papi.LeagueDeckInfo{SeasonId: season.Id, DeckType: penum.LeagueDeckType(i + 1), DeckPositions: d})
		}
		m, err := seasonMember(ctx, suid, season)
		if errors.Is(err, errLeagueAggregating) {
			resp = &papi.LeagueTopResponse{SeasonInfo: season, DeckInfos: infos, CommonResponse: viber.NewCommonResponse(nil)}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if err = checkin(ctx, m, now, decks); err != nil {
			return nil, err
		}
		result, err := viber.LeagueSeasonResult(ctx, m)
		if err != nil {
			return nil, err
		}
		cards, err := cardResults(ctx, m)
		if err != nil {
			return nil, err
		}
		season.RewardInfo = viber.LeagueRewardInfo(m.Grade, m.HighestGrade)
		resp = &papi.LeagueTopResponse{
			SeasonInfo:            season,
			SeasonResultInfo:      result,
			SeasonCardResultInfos: cards,
			RankExistInfo:         &papi.LeagueRankExistInfo{IsPointExist: result.MemberAmount > 0},
			CommonResponse:        viber.NewCommonResponse(nil),
		}
		resp.DeckInfos = infos
		byCard := map[string]*papi.LeagueSeasonCardResultInfo{}
		for _, row := range cards {
			byCard[row.CardInfo.CardId] = row
		}
		for i, metric := range []string{"highest", "rate", "mvp"} {
			board, err := opuser.ListLeagueCardRanks(ctx, m.Season, m.Division, metric)
			if err != nil {
				return nil, err
			}
			resp.RankExistInfo.CardRankExistInfos = append(resp.RankExistInfo.CardRankExistInfos, &papi.LeagueCardRankExistInfo{ResultType: penum.LeagueSeasonCardResultType(i + 1), IsExist: len(board) > 0})
			ordinal := map[string]int32{}
			for idx, r := range board {
				ordinal[r.CardID]++
				own := byCard[r.CardID]
				if r.SUID != m.SUID || own == nil {
					continue
				}
				rank := int32(idx + 1)
				switch metric {
				case "highest":
					own.HighestScoreLeagueRank, own.HighestScoreCardRank = rank, ordinal[r.CardID]
				case "rate":
					own.SkillActivationRateLeagueRank, own.SkillActivationRateCardRank = rank, ordinal[r.CardID]
				case "mvp":
					own.MvpCountLeagueRank, own.MvpCountCardRank = rank, ordinal[r.CardID]
				}
			}
		}
		days, err := opuser.ListLeagueDays(ctx, m.Season, suid)
		if err != nil {
			return nil, err
		}
		for _, d := range days {
			if !d.Settled || d.Result == nil {
				continue
			}
			resp.DailyResultInfos = append(resp.DailyResultInfos, d.Result)
			history := &papi.LeagueDeckHistoryInfo{Date: d.Date, DeckACards: d.CardsA, DeckBCards: d.CardsB}
			for _, b := range d.Battles {
				if b.DeckASelfScore > b.DeckAOpponentScore {
					history.DeckAWinCount++
				} else {
					history.DeckALoseCount++
				}
				if b.DeckBSelfScore > b.DeckBOpponentScore {
					history.DeckBWinCount++
				} else {
					history.DeckBLoseCount++
				}
			}
			resp.DeckInfos[0].WinCount += history.DeckAWinCount
			resp.DeckInfos[0].LoseCount += history.DeckALoseCount
			resp.DeckInfos[1].WinCount += history.DeckBWinCount
			resp.DeckInfos[1].LoseCount += history.DeckBLoseCount
			resp.DeckHistoryInfos = append(resp.DeckHistoryInfos, history)
			if resp.NewsInfo == nil {
				resp.NewsInfo = &papi.LeagueNewsInfo{
					Date:                    d.Date,
					Headline:                d.Result.Headline,
					DeckACards:              d.CardsA,
					DeckAWinCount:           history.DeckAWinCount,
					DeckALoseCount:          history.DeckALoseCount,
					DeckBCards:              d.CardsB,
					DeckBWinCount:           history.DeckBWinCount,
					DeckBLoseCount:          history.DeckBLoseCount,
					BeforePoint:             d.Point,
					MvpCardId:               d.Result.MvpCardId,
					MvpSeasonCardResultInfo: byCard[d.Result.MvpCardId],
				}
			}
		}
		if m.NewsReadDate < m.LatestResultDate {
			m.NewsReadDate = m.LatestResultDate
			if err := opuser.SaveLeagueSeason(ctx, m); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
