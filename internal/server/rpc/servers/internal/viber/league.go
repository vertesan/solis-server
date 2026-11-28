package viber

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func gradeName(grade int32) string { return fmt.Sprintf("リーグ%d", grade) }
func LeagueSeasonResult(ctx context.Context, r *umodel.LeagueSeason) (*papi.LeagueSeasonResultInfo, error) {
	rank, err := opuser.LeagueRank(ctx, r)
	if err != nil {
		return nil, err
	}
	count, err := opuser.CountLeague(ctx, r)
	if err != nil {
		return nil, err
	}
	upgrade := count / 4
	down := count - upgrade + 1
	typ := penum.LeagueSeasonResultType_LeagueSeasonResultType_Stay
	if r.Joined && rank > 0 && r.Grade < 5 && int64(rank) <= upgrade {
		typ = penum.LeagueSeasonResultType_LeagueSeasonResultType_Upgrade
	} else if r.Grade > 1 && int64(rank) >= down {
		typ = penum.LeagueSeasonResultType_LeagueSeasonResultType_Downgrade
	}
	return &papi.LeagueSeasonResultInfo{
		LeagueGradeName:          gradeName(r.Grade),
		HighestLeagueGradeName:   gradeName(5),
		LowestLeagueGradeName:    gradeName(1),
		UpgradeLeagueGradeName:   gradeName(min(5, r.Grade+1)),
		DowngradeLeagueGradeName: gradeName(max(1, r.Grade-1)),
		UpgradeRankThreshold:     upgrade,
		DowngradeRankThreshold:   down,
		MemberAmount:             int32(min(count, 1<<31-1)),
		SeasonResultType:         typ,
		Rank:                     rank,
		Point:                    r.Point,
		WinCount:                 r.Wins,
		LoseCount:                r.Losses,
	}, nil
}

// FinalLeagueResult returns nil while this cohort still has a checked-in
// day's results outstanding. The snapshot is shared by display, promotion
// and collection; none of those may evaluate a later, different rank.
func FinalLeagueResult(ctx context.Context, row *umodel.LeagueSeason, now int64) (*papi.LeagueSeasonResultInfo, error) {
	if row.FinalResult != nil {
		return row.FinalResult, nil
	}
	if now <= row.EndsAt {
		return nil, nil
	}
	pending, err := opuser.LeagueCohortPending(ctx, row)
	if err != nil || pending {
		return nil, err
	}
	result, err := LeagueSeasonResult(ctx, row)
	if err != nil {
		return nil, err
	}
	if err := opuser.FreezeLeagueResult(ctx, row, result); err != nil {
		return nil, err
	}
	return row.FinalResult, nil
}
func CurrentLeagueInfo(ctx context.Context, suid string, now int64) (*papi.HomeLeagueInfo, error) {
	if err := RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_League); err != nil {
		if status.Code(err) == codes.PermissionDenied {
			return nil, nil
		}
		return nil, err
	}
	season := competition.League(now)
	day := competition.Day(now)
	statusType := penum.LeagueStatusType_LeagueStatusType_Prepare
	if now >= day+12*3600000 && now < day+15*3600000 {
		statusType = penum.LeagueStatusType_LeagueStatusType_Battle
	}
	battleEnd := season.NextBattleStartTime + 3*3600000
	if statusType == penum.LeagueStatusType_LeagueStatusType_Battle {
		battleEnd = day + 15*3600000
	}
	positions, err := opuser.LeaguePositions(ctx, suid, season.Id)
	if err != nil {
		return nil, err
	}
	info := &papi.HomeLeagueInfo{
		StatusType:               statusType,
		NextBattleStartTime:      season.NextBattleStartTime,
		BattleEndTime:            battleEnd,
		NextSeasonStartTime:      season.EndTime + 1000,
		IsNewSeasonNotJoined:     len(positions[0])+len(positions[1]) == 0,
		IsRemainingImperfectDeck: len(positions[0]) != 5 || len(positions[1]) != 5,
	}
	member, err := opuser.FindLeagueSeason(ctx, season.Id, suid)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}
	info.IsNewSeasonNotJoined = member == nil || !member.Joined
	if member != nil {
		info.IsNewsUnread = member.LatestResultDate > member.NewsReadDate
	}
	for i, p := range positions {
		info.DeckInfos = append(info.DeckInfos, &papi.HomeLeagueDeckInfo{SeasonId: season.Id, DeckType: penum.LeagueDeckType(i + 1), DeckPositions: p})
	}
	return info, nil
}
func LeagueRewardInfo(grade, highest int32) *papi.LeagueSeasonRewardInfo {
	medals := func(n int32) string { return fmt.Sprintf("rd_auto;item;item-league_medal;%d", n) }
	base := 100 * grade
	extra := int32(0)
	if grade >= highest && grade < 5 {
		extra = 100
	}
	return &papi.LeagueSeasonRewardInfo{UpgradeRewardId: medals(base + extra), StayRewardId: medals(base), DowngradeRewardId: medals(base)}
}
func ReceiveEndedLeagueSeason(ctx context.Context, suid string, now int64, updated *papi.UpdatedData) (*papi.LeagueRewardResultInfo, error) {
	row, err := opuser.UnclaimedLeagueSeason(ctx, suid, now)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result, err := FinalLeagueResult(ctx, row, now)
	if err != nil || result == nil {
		return nil, err
	}
	options := LeagueRewardInfo(row.Grade, row.HighestGrade)
	rid := options.StayRewardId
	if result.SeasonResultType == penum.LeagueSeasonResultType_LeagueSeasonResultType_Upgrade {
		rid = options.UpgradeRewardId
	} else if result.SeasonResultType == penum.LeagueSeasonResultType_LeagueSeasonResultType_Downgrade {
		rid = options.DowngradeRewardId
	}
	resources, err := ResolveRewardResources(ctx, rid, 1)
	if err != nil {
		return nil, err
	}
	out := &papi.LeagueRewardResultInfo{
		LeagueSeasonName:       strings.TrimPrefix(row.Season, "league-season-"),
		LeagueGradeName:        result.LeagueGradeName,
		SeasonResultType:       result.SeasonResultType,
		Point:                  row.Point,
		Rank:                   result.Rank,
		WinCount:               row.Wins,
		LoseCount:              row.Losses,
		HighestLeagueGradeName: result.HighestLeagueGradeName,
	}
	for _, r := range resources {
		if _, err := GrantExchangeRewards(ctx, suid, r, updated); err != nil {
			return nil, err
		}
		out.Rewards = append(out.Rewards, &ptransaction.Reward{ResourceType: r.ResourceType, ResourceId: r.ResourceId, Amount: int64(r.Amount)})
	}
	row.RewardReceived = true
	return out, opuser.SaveLeagueSeason(ctx, row)
}
