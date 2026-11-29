package pvp

import (
	"context"
	"math"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/makino/consts"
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
		m, err := match(ctx, req.GetPvpSeasonId(), req.GetOpponentId(), req.GetDeckNumber(), now.UnixMilli())
		if err != nil {
			return nil, err
		}
		self, battle, own := m.self, m.battle, m.own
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
		var input *live.Input
		if m.rival.player == nil {
			input, err = viber.PrepareTrainingBattle(ctx, q, seed, self.SUID, own, m.rival.info)
		} else {
			input, err = viber.PreparePlayerBattle(ctx, q, seed, self.SUID, own, m.rival.player.SUID, m.other)
		}
		if err != nil {
			return nil, err
		}
		result, err := live.Simulate(ctx, input)
		if err != nil {
			return nil, err
		}
		result.DetailLogId = battle.Quest.Id
		add := competition.PvpRatingChange(self.Point, m.rival.info.Point, result.Cleared)
		if add > 0 && self.Point > math.MaxInt64-add {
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
		ids := []string{self.SUID}
		if m.rival.player != nil {
			ids = append(ids, m.rival.player.SUID)
		}
		all, err := viber.LoadBattleProfiles(ctx, ids)
		if err != nil {
			return nil, err
		}
		resp.Profile = all[self.SUID]
		if m.rival.player != nil {
			resp.OpponentProfile = all[m.rival.player.SUID]
		} else {
			resp.OpponentProfile, err = trainingOpponentProfile(ctx, m.rival.info)
			if err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}

func trainingOpponentProfile(ctx context.Context, npc *papi.PvpOpponentInfo) (*papi.AllProfileInfo, error) {
	// The versus screen resolves both players' hierarchy grades before it
	// starts playback. An NPC is unranked, but still needs a real grade.
	grades, err := opmaster.FindAllHierarchyDetailGrades(ctx)
	if err != nil {
		return nil, err
	}
	grade, err := viber.ResolveHierarchyDetailGrade(grades, 0, 0)
	if err != nil {
		return nil, err
	}
	return &papi.AllProfileInfo{
		Profile: &papi.ProfileInfo{
			UserId:          npc.OpponentId,
			Name:            npc.Name,
			ManagerLevel:    npc.ManagerLevel,
			EmblemId:        consts.InitialEmblemID,
			BackgroundType:  penum.ProfileBackgroundType_ProfileBackgroundType_Default,
			LayoutType:      penum.ProfileLayoutType_ProfileLayoutType_A,
			InformationType: penum.ProfileInformationType_ProfileInformationType_Many1,
			ColorType:       penum.ProfileColorType_ProfileColorType_Black1,
		},
		Hierarchy: &papi.HierarchyProfileInfo{DetailGradeId: grade.Id},
	}, nil
}
