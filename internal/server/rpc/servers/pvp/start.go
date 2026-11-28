package pvp

import (
	"context"
	"math"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/makino/live"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"github.com/vertesan/solis-server/internal/utils/mcontext"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *PvpServer) Start(ctx context.Context, req *papi.PvpStartRequest) (*papi.PvpStartResponse, error) {
	ctx, err := mcontext.WithLiveRequest(ctx)
	if err != nil {
		return nil, err
	}
	seed, now, _ := mcontext.GetLiveRequest(ctx)
	var resp *papi.PvpStartResponse
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		self, rival, own, other, battle, err := match(ctx, req.GetPvpSeasonId(), req.GetOpponentId(), req.GetDeckNumber(), now.UnixMilli())
		if err != nil {
			return nil, err
		}
		updated := &papi.UpdatedData{}
		if req.UsePvpTicket {
			if self.Used < battle.Season.ChallengeCount || self.Tickets >= 3 {
				return nil, viber.FailedPreconditionf("battle pass is unavailable")
			}
			if _, err = viber.ConsumeExchangeItemStacks(ctx, self.SUID, "item-pvp_ticket", 1, updated); err != nil {
				return nil, status.Error(codes.FailedPrecondition, "battle pass unavailable")
			}
			self.Tickets++
		} else {
			if self.Used >= battle.Season.ChallengeCount {
				return nil, viber.FailedPreconditionf("daily challenges exhausted")
			}
			self.Used++
		}
		q := viber.BattleQuest(battle.Quest)
		input, err := viber.PreparePlayerBattle(ctx, q, seed, self.SUID, own, rival.SUID, other)
		if err != nil {
			return nil, err
		}
		result, err := live.Simulate(ctx, input)
		if err != nil {
			return nil, err
		}
		add := int64(30)
		if result.Cleared {
			add = 100 + min(int64(30), max(int64(-30), (rival.Point-self.Point)/10))
		}
		if self.Point > math.MaxInt64-add {
			return nil, viber.FailedPreconditionf("rating overflow")
		}
		self.Point += add
		self.DeckNumber = req.DeckNumber
		self.DeckName = own.Name
		self.Positions = own.Positions
		self.Cards, err = viber.BattleFormationCards(ctx, self.SUID, own)
		if err != nil {
			return nil, err
		}
		if err = opuser.SavePvpSeason(ctx, self); err != nil {
			return nil, err
		}
		rank, err := opuser.PvpRank(ctx, self)
		if err != nil {
			return nil, err
		}
		reward := competition.PvpReward(battle.Rewards, int64(rank))
		resources, err := viber.ResolveRewardResources(ctx, reward.ChallengeRewardId, 1)
		if err != nil {
			return nil, err
		}
		resp = &papi.PvpStartResponse{Result: result, AddPoint: add, Point: self.Point, Rank: rank, CommonResponse: viber.NewCommonResponse(updated)}
		for _, r := range resources {
			grants, err := viber.GrantExchangeRewards(ctx, self.SUID, r, updated)
			if err != nil {
				return nil, err
			}
			resp.ChallengeRewards = append(resp.ChallengeRewards, grants...)
		}
		chars := viber.LiveResultCharacterIDs(input, result)
		mastery := &papi.QuestReward{}
		if err = viber.GrantLiveMastery(ctx, self.SUID, q.MusicId, chars, 1, mastery, updated); err != nil {
			return nil, err
		}
		resp.MusicMasteryRewards = mastery.MusicMasteryRewards
		targets := append([]string{q.Id}, chars...)
		types := []penum.MissionType{penum.MissionType_MissionType_QuestPvpPlayCount, penum.MissionType_MissionType_CharacterQuestPvpPlayCount}
		if result.Cleared {
			types = append(types, penum.MissionType_MissionType_QuestPvpClearCount, penum.MissionType_MissionType_CharacterQuestAllClearCount, penum.MissionType_MissionType_QuestAllClearCount)
		}
		for _, typ := range types {
			missions, err := viber.AdvanceUserMissions(ctx, self.SUID, typ, 1, targets...)
			if err != nil {
				return nil, err
			}
			for _, m := range missions {
				viber.PutUpdatedMission(updated, m)
			}
		}
		scoreMissions, err := viber.ReachUserMissions(ctx, self.SUID, penum.MissionType_MissionType_CharacterQuestPvpScoreAchievement, result.UserInfos[0].UserResult.Score, targets...)
		if err != nil {
			return nil, err
		}
		for _, m := range scoreMissions {
			viber.PutUpdatedMission(updated, m)
		}
		all, err := viber.LoadBattleProfiles(ctx, []string{self.SUID, rival.SUID})
		if err != nil {
			return nil, err
		}
		resp.Profile, resp.OpponentProfile = all[self.SUID], all[rival.SUID]
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
