package guild

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (s *GuildServer) Top(ctx context.Context, _ *papi.Empty) (*papi.GuildTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	var response *papi.GuildTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}

		var updated *papi.UpdatedData
		var rewardAmount int32
		now := time.Now().UnixMilli()
		firstVisit := user.GetGuildId() != "" && !viber.SameJSTDay(user.GetLastGuildCheckTime(), now)
		if firstVisit {
			updated = &papi.UpdatedData{}
			rewardAmount, err = guildDailyCheckInReward(ctx, suid)
			if err != nil {
				return nil, err
			}

			user.LastGuildCheckTime = now
			if err := opuser.UpsertUser(ctx, suid, user); err != nil {
				return nil, err
			}
			updated.User = user

			if _, err := viber.GrantExchangeRewards(ctx, suid, &pmaster.RewardResource{
				ResourceType: penum.ResourceType_ResourceType_GuildMedal,
				Amount:       rewardAmount,
			}, updated); err != nil {
				return nil, err
			}

			totalCount, err := opuser.FindUserTotalCount(ctx, suid)
			if err != nil {
				if !errors.Is(err, mongo.ErrNoDocuments) {
					return nil, err
				}
				totalCount = &ptransaction.UserTotalCount{}
			}
			if totalCount.GetGuildCheckInCount() == math.MaxInt64 {
				return nil, viber.FailedPreconditionf("guild check-in count limit reached")
			}
			totalCount.GuildCheckInCount++
			if err := opuser.UpsertUserTotalCount(ctx, suid, totalCount); err != nil {
				return nil, err
			}
			updated.TotalCount = totalCount

			checkInMissions, err := viber.AdvanceUserMissions(
				ctx,
				suid,
				penum.MissionType_MissionType_GuildCheckInCount,
				1,
			)
			if err != nil {
				return nil, err
			}
			totalMissions, err := viber.AdvanceUserMissions(
				ctx,
				suid,
				penum.MissionType_MissionType_GuildCheckInTotalCount,
				1,
			)
			if err != nil {
				return nil, err
			}
			updated.Missions = appendUniqueGuildMissions(checkInMissions, totalMissions)
		}

		season, err := seasonPanel(ctx, suid, user, now, firstVisit)
		if err != nil {
			return nil, err
		}
		response = &papi.GuildTopResponse{
			RewardGuildMedalAmount: rewardAmount,
			GvgSeasonInfo:          season,
			ExchangeBoothId:        "",
			CommonResponse:         viber.NewCommonResponse(updated),
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}

const (
	guildDailyCheckInBaseMedalAmount     int64 = 50
	guildDailyCheckInFallbackMedalAmount int32 = 100
)

func guildDailyCheckInReward(ctx context.Context, suid string) (int32, error) {
	staffs, err := opuser.FindAllUserStaffs(ctx, suid)
	if err != nil {
		return 0, err
	}
	enhanceCount, err := viber.CurrentStaffEnhanceCount(staffs)
	if err != nil {
		return 0, err
	}
	advantage, err := opmaster.FindTotalStaffEnhanceAdvantage(ctx, enhanceCount)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return guildDailyCheckInFallbackMedalAmount, nil
		}
		return 0, err
	}
	if !advantage.GetIsDataExist() {
		return guildDailyCheckInFallbackMedalAmount, nil
	}
	if advantage.GetAdvantagePermil() < 0 {
		return 0, viber.FailedPreconditionf("staff check-in advantage is invalid")
	}
	amount := guildDailyCheckInBaseMedalAmount +
		guildDailyCheckInBaseMedalAmount*int64(advantage.GetAdvantagePermil())/1000
	if amount <= 0 || amount > math.MaxInt32 {
		return 0, viber.FailedPreconditionf("guild check-in reward is invalid")
	}
	return int32(amount), nil
}

func appendUniqueGuildMissions(groups ...[]*ptransaction.UserMission) []*ptransaction.UserMission {
	result := make([]*ptransaction.UserMission, 0)
	indexByID := make(map[string]int)
	for _, group := range groups {
		for _, mission := range group {
			if index, exists := indexByID[mission.GetMissionId()]; exists {
				result[index] = mission
				continue
			}
			indexByID[mission.GetMissionId()] = len(result)
			result = append(result, mission)
		}
	}
	return result
}

func seasonPanel(ctx context.Context, suid string, u *ptransaction.User, now int64, firstVisit bool) (*papi.GuildGvgSeasonInfo, error) {
	s := union.At(now)
	if u.GuildId == "" || now >= s.AggregateEnd() {
		return nil, nil
	}
	b, err := union.Standings(ctx, s, u.DivisionId)
	if err != nil {
		return nil, err
	}
	guild := b.Results[u.GuildId]
	if guild == nil {
		return nil, viber.FailedPreconditionf("union is missing")
	}
	cur := min(s.Match, int32(7))
	info := &papi.GuildGvgSeasonInfo{Name: s.Info().Name, MatchNumber: cur, MatchEndTime: s.Start + int64(cur)*union.Day, GuildRank: guild.SeasonRank, AggregateEndTime: s.AggregateEnd(), IsAggregate: !s.Active(), WinRewardId: s.Info().WinRewardId}
	self, err := opuser.FindGvgSeason(ctx, suid, s.Number)
	if err != nil {
		return nil, err
	}
	info.IsRemainingChallenge = s.Active() && (self == nil || !self.Challenged[cur-1])
	info.IsCurrentMatchWin = self != nil && self.Won[cur-1]
	leaders, err := opuser.GvgLeaders(ctx, s.Number, u.DivisionId, u.GuildId, 10)
	if err != nil {
		return nil, err
	}
	for i, row := range leaders {
		if row.Ranking != nil {
			info.Ranks = append(info.Ranks, &papi.GuildGvgRankInfo{Name: row.Ranking.Name, Point: row.TotalPoint, Rank: int32(i + 1)})
		}
	}
	if !firstVisit {
		return info, nil
	}
	if previous, ok := union.MatchFor(b.Matches, u.GuildId, s.Match-1); ok {
		m := b.Info(s, previous, u.GuildId)
		info.PreMatchResult = &papi.GuildGvgSeasonMatchResult{MatchNumber: m.MatchNumber, OpponentGuildId: m.OpponentGuildId, Point: m.Point, OpponentPoint: m.OpponentPoint, ResultType: m.ResultType}
		doc := b.Scores[previous]
		mvp, id := doc.MVPA, doc.MvpSuidA
		if previous.B == u.GuildId {
			mvp, id = doc.MVPB, doc.MvpSuidB
		}
		if mvp != nil {
			manager, err := opuser.FindUser(ctx, id)
			if err == nil {
				info.PreMatchResult.MvpInfo = &papi.GuildGvgMatchRankInfo{Name: manager.Name, EmblemId: manager.EmblemId, ManagerLevel: manager.ManagerLevel, Point: mvp.Point, Rank: 1}
			} else if !errors.Is(err, mongo.ErrNoDocuments) {
				return nil, err
			}
		}

	}
	return info, nil
}
