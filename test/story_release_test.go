package test

import (
	"context"
	"errors"
	"testing"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestStoryReleaseEpisodeScenario(t *testing.T) {
	setupTestUser(t)
	ctx := context.Background()
	client := papi.NewStoryClient(testConfig.GrpcConn)
	// The captured episodes became free in later official master releases.
	// Verify that those episodes cannot be bought, then exercise the paid
	// flow with an actual, currently eligible pair if the installed pack has one.
	parts, err := opmaster.FindAllStoryParts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range parts {
		if part.Id != "st-part-group-05" {
			continue
		}
		for _, chapter := range part.Chapters {
			if chapter.Chapter != 5 || chapter.Route != 1 {
				continue
			}
			for _, ep := range chapter.Episodes {
				if ep.Episode == 1 && ep.IsReleased {
					if err := opuser.DeleteUserStory(ctx, testConfig.TestUserSuid, ep.StoryId); err != nil {
						t.Fatal(err)
					}
					profileReject(t, codes.FailedPrecondition, client.ReleaseEpisode, &papi.StoryReleaseEpisodeRequest{StoryPartId: part.Id, Chapter: 5, Route: 1, Episode: 1})
				}
			}
		}
	}
	t.Run("paid release followed by a read-gated episode", func(t *testing.T) {
		var part *pmaster.StoryPart
		var request *papi.StoryReleaseEpisodeRequest
		var cost *pmaster.StoryEpisodeConsumption
		var ids []string
		var nextEpisode int32
	search:
		for _, p := range parts {
			if p.StoryEpisodeConsumptionId == "" || p.PointType == penum.PointType_PointType_Unknown {
				continue
			}
			for _, ch := range p.Chapters {
				for i := 1; i < len(ch.Episodes); i++ {
					first, next := ch.Episodes[i-1], ch.Episodes[i]
					if first.IsReleased || next.IsReleased || first.StoryId == "" || next.StoryId == "" {
						continue
					}
					// A read-story condition connects the two releases; unrelated
					// chapters can have independent manager-level and quest gates.
					requiresFirst := false
					for _, id := range []string{next.ViewConditionId, next.UnlockConditionId} {
						if id == "" {
							continue
						}
						cond, err := opmaster.FindCondition(ctx, id)
						if err != nil {
							t.Fatal(err)
						}
						for _, setting := range cond.Settings {
							if setting.GetReadStory().GetStoryId() == first.StoryId {
								requiresFirst = true
							}
						}
					}
					if !requiresFirst {
						continue
					}
					for _, id := range []string{first.StoryId, next.StoryId} {
						if err := opuser.DeleteUserStory(ctx, testConfig.TestUserSuid, id); err != nil {
							t.Fatal(err)
						}
					}
					baseCost, err := opmaster.FindStoryEpisodeConsumption(ctx, p.StoryEpisodeConsumptionId, 1)
					if err != nil {
						t.Fatal(err)
					}
					if err := opuser.UpsertUserPoint(ctx, testConfig.TestUserSuid, &ptransaction.UserPoint{PointType: p.PointType, Amount: int64(baseCost.RequiredStoryPoint) - 1}); err != nil {
						t.Fatal(err)
					}
					probe := &papi.StoryReleaseEpisodeRequest{StoryPartId: p.Id, Chapter: ch.Chapter, Route: ch.Route, Episode: first.Episode}
					_, err = profileInvoke(t, client.ReleaseEpisode, probe)
					if status.Code(err) == codes.FailedPrecondition {
						continue
					}
					if status.Code(err) != codes.ResourceExhausted {
						t.Fatalf("insufficient points for %v: %v", probe, err)
					}
					part, request, cost, ids, nextEpisode = p, probe, baseCost, []string{first.StoryId, next.StoryId}, next.Episode
					break search
				}
			}
		}
		if part == nil {
			t.Skip("installed master has no accessible paid episode followed by a read-gated paid episode")
		}
		if err := opuser.UpsertUserPoint(ctx, testConfig.TestUserSuid, &ptransaction.UserPoint{PointType: part.GetPointType(), Amount: 1000}); err != nil {
			t.Fatal(err)
		}
		first := profileCall(t, client.ReleaseEpisode, request)
		if len(first.GetCommonResponse().GetUpdatedData().GetStories()) != 1 || first.GetCommonResponse().GetUpdatedData().GetStories()[0].GetStoryId() != ids[0] ||
			first.GetCommonResponse().GetUpdatedData().GetStories()[0].GetStatusType() != penum.StoryStatusType_StoryStatusType_Unread {
			t.Fatalf("release did not unlock the captured story as unread: %v", first)
		}
		point, err := opuser.FindUserPoint(ctx, testConfig.TestUserSuid, part.GetPointType())
		if err != nil || point.GetAmount() != 1000-int64(cost.GetRequiredStoryPoint()) {
			t.Fatalf("release charged an incorrect master cost: %v", err)
		}
		profileReject(t, codes.FailedPrecondition, client.ReleaseEpisode, request)
		request.Episode = nextEpisode
		profileReject(t, codes.FailedPrecondition, client.ReleaseEpisode, request)
		profileCall(t, client.Read, &papi.StoryReadRequest{StoryId: ids[0]})
		second := profileCall(t, client.ReleaseEpisode, request)
		if len(second.GetCommonResponse().GetUpdatedData().GetStories()) != 1 || second.GetCommonResponse().GetUpdatedData().GetStories()[0].GetStoryId() != ids[1] {
			t.Fatalf("reading the first episode did not permit unlocking the next: %v", second)
		}
		get := profileCall(t, papi.NewUserClient(testConfig.GrpcConn).Get, &papi.Empty{})
		for i, id := range ids {
			found := false
			for _, story := range get.GetStories() {
				if story.GetStoryId() == id {
					found = true
					want := penum.StoryStatusType_StoryStatusType_Unread
					if i == 0 {
						want = penum.StoryStatusType_StoryStatusType_Read
					}
					if story.GetStatusType() != want {
						t.Fatalf("User.Get story state = %s, want %s", story.GetStatusType(), want)
					}
				}
			}
			if !found {
				t.Fatalf("User.Get omitted unlocked story %s", id)
			}
		}
	})
}

func TestStoryReleaseEscalatingCostScenario(t *testing.T) {
	setupTestUser(t)
	ctx := context.Background()
	client := papi.NewStoryClient(testConfig.GrpcConn)
	type paidEpisode struct {
		request *papi.StoryReleaseEpisodeRequest
		storyID string
	}
	var part *pmaster.StoryPart
	var episodes []paidEpisode
	var previousCost, increasedCost int64
	boundary := -1
	// Find the first real increasing-price boundary instead of assuming the
	// captured five-point group catalog is representative of all story parts.
	for _, partID := range []string{"st-part-group-01", "st-part-group-02"} {
		candidate, err := opmaster.FindStoryPart(ctx, partID)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if candidate.GetStoryEpisodeConsumptionId() == "" {
			continue
		}
		part, episodes = candidate, nil
		seen := make(map[string]bool)
		for _, chapter := range part.GetChapters() {
			for _, episode := range chapter.GetEpisodes() {
				if episode.GetIsReleased() || episode.GetStoryId() == "" || seen[episode.GetStoryId()] {
					continue
				}
				seen[episode.GetStoryId()] = true
				episodes = append(episodes, paidEpisode{
					request: &papi.StoryReleaseEpisodeRequest{StoryPartId: part.GetId(), Chapter: chapter.GetChapter(), Route: chapter.GetRoute(), Episode: episode.GetEpisode()},
					storyID: episode.GetStoryId(),
				})
			}
		}
		previousCost = 0
		for i := range episodes {
			cost, err := opmaster.FindStoryEpisodeConsumption(ctx, part.GetStoryEpisodeConsumptionId(), int32(i+1))
			if err != nil {
				t.Fatal(err)
			}
			current := int64(cost.GetRequiredStoryPoint())
			if previousCost > 0 && current > previousCost {
				boundary, increasedCost = i, current
				break
			}
			previousCost = current
		}
		if boundary >= 0 {
			break
		}
	}
	if boundary < 0 {
		t.Skip("current group-01 and group-02 master catalogs contain no increasing story-point cost boundary")
	}
	t.Logf("testing %s release counts %d -> %d, master costs %d -> %d", part.GetId(), boundary, boundary+1, previousCost, increasedCost)
	// Set the configured user's progression just before this boundary. Earlier
	// paid stories are read so their real next-episode conditions are satisfied.
	for i, episode := range episodes {
		if i < boundary-1 {
			if err := opuser.UpsertUserStory(ctx, testConfig.TestUserSuid, &ptransaction.UserStory{
				StoryId: episode.storyID, StatusType: penum.StoryStatusType_StoryStatusType_Read,
			}); err != nil {
				t.Fatal(err)
			}
		} else if err := opuser.DeleteUserStory(ctx, testConfig.TestUserSuid, episode.storyID); err != nil {
			t.Fatal(err)
		}
	}
	setPoints := func(amount int64) {
		t.Helper()
		if err := opuser.UpsertUserPoint(ctx, testConfig.TestUserSuid, &ptransaction.UserPoint{PointType: part.GetPointType(), Amount: amount}); err != nil {
			t.Fatal(err)
		}
	}
	assertPoints := func(expected int64) {
		t.Helper()
		point, err := opuser.FindUserPoint(ctx, testConfig.TestUserSuid, part.GetPointType())
		if err != nil || point.GetAmount() != expected {
			t.Fatalf("story point balance = %d, want %d: %v", point.GetAmount(), expected, err)
		}
	}
	setPoints(previousCost)
	profileCall(t, client.ReleaseEpisode, episodes[boundary-1].request)
	assertPoints(0)
	profileCall(t, client.Read, &papi.StoryReadRequest{StoryId: episodes[boundary-1].storyID})
	setPoints(previousCost)
	profileReject(t, codes.ResourceExhausted, client.ReleaseEpisode, episodes[boundary].request)
	assertPoints(previousCost)
	if _, err := opuser.FindUserStory(ctx, testConfig.TestUserSuid, episodes[boundary].storyID); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatalf("failed increased-price unlock created a story: %v", err)
	}
	setPoints(increasedCost)
	released := profileCall(t, client.ReleaseEpisode, episodes[boundary].request)
	assertPoints(0)
	stories := released.GetCommonResponse().GetUpdatedData().GetStories()
	if len(stories) != 1 || stories[0].GetStoryId() != episodes[boundary].storyID || stories[0].GetStatusType() != penum.StoryStatusType_StoryStatusType_Unread {
		t.Fatalf("increased-price unlock returned an incorrect story delta: %v", stories)
	}
	profileReject(t, codes.FailedPrecondition, client.ReleaseEpisode, episodes[boundary].request)
	assertPoints(0)
}
