package forum

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

type ForumServer struct{ papi.UnimplementedForumServer }

const threadPage = 100
const replyPage = 50

func forumRequest[T any](ctx context.Context, write bool, fn func(context.Context, string) (*T, error)) (*T, error) {
	suid := viber.GetSuid(ctx).String()
	var result *T
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_Forum); err != nil {
			return nil, err
		}
		if write {
			// An existing-user write ensures account deletion racing a post or reaction
			// retries the transaction rather than leaving a new document after cleanup.
			if _, err := opuser.FindAndUpdateUser(ctx, suid, bson.M{"$inc": bson.M{"forumRevision": 1}}, options.FindOneAndUpdate().SetReturnDocument(options.After)); err != nil {
				return nil, err
			}
		}
		var err error
		result, err = fn(ctx, suid)
		return nil, err
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return result, nil
}
func settings(ctx context.Context) (*pmaster.Setting, error) {
	id, err := config.GetGameSettingId()
	if err != nil {
		return nil, err
	}
	return opmaster.FindSetting(ctx, id)
}
func validText(s string, maxRunes int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxRunes
}
func threadView(t *smodel.ForumThread, pinned bool, now int64) *papi.ForumThreadInfo {
	age := max(int64(1), (max(int64(0), now-t.Created)/int64(time.Hour/time.Millisecond))+1)
	return &papi.ForumThreadInfo{Id: t.ID, Title: t.Title, ReplyCount: t.Replies, IsBookmarked: pinned, LastUpdatedTime: t.Updated, Power: int32(int64(t.Replies) * 24 / age)}
}
func incrementForumCount(ctx context.Context, suid string, like bool, updated *papi.UpdatedData) error {
	total, err := opuser.FindUserTotalCount(ctx, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		total = new(ptransaction.UserTotalCount)
	} else if err != nil {
		return err
	}
	counter := &total.ForumCreateReplyCount
	if like {
		counter = &total.ForumLikeCount
	}
	if *counter == math.MaxInt64 {
		return viber.FailedPreconditionf("forum count limit reached")
	}
	(*counter)++
	if err := opuser.UpsertUserTotalCount(ctx, suid, total); err != nil {
		return err
	}
	updated.TotalCount = total
	if like {
		for _, kind := range []penum.MissionType{penum.MissionType_MissionType_ForumLikeCount, penum.MissionType_MissionType_ForumLikeTotalCount} {
			ms, err := viber.AdvanceUserMissions(ctx, suid, kind, 1)
			if err != nil {
				return err
			}
			for _, m := range ms {
				viber.PutUpdatedMission(updated, m)
			}
		}
	}
	return nil
}
func addReply(ctx context.Context, suid string, t *smodel.ForumThread, text string, now int64, setting *pmaster.Setting, updated *papi.UpdatedData) error {
	if t.Replies >= setting.ForumMaxReplyAmount {
		return viber.FailedPreconditionf("thread is full")
	}
	u, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return err
	}
	p, err := opuser.FindUserPublic(ctx, suid)
	if err != nil {
		return err
	}
	if err = opsolis.NewForumReply(ctx, t, &smodel.ForumReply{ThreadID: t.ID, Author: suid, PublicID: p.PublicUserId, Name: u.Name, Content: text, Created: now}); err != nil {
		return err
	}
	return incrementForumCount(ctx, suid, false, updated)
}

func setReplyLike(ctx context.Context, suid, thread string, number int32, enabled bool) (*papi.CommonResponse, error) {
	if thread == "" || number <= 0 {
		return nil, viber.InvalidArgumentf("thread and positive reply number required")
	}
	reply, err := opsolis.ForumReply(ctx, thread, number)
	if err != nil {
		return nil, err
	}
	if reply.Deleted || reply.Author == suid {
		return nil, viber.FailedPreconditionf("cannot react to own or deleted reply")
	}
	if enabled {
		key := opsolis.EdgeKey(suid, "block", reply.Author)
		blocks, err := opsolis.ForumEdges(ctx, []string{key})
		if err != nil {
			return nil, err
		}
		if blocks[key] != nil {
			return nil, viber.FailedPreconditionf("reply author is blocked")
		}
	}
	edge := &smodel.ForumEdge{ID: opsolis.EdgeKey(suid, "like", opsolis.ForumReplyKey(thread, number)), Owner: suid, Kind: "like", ThreadID: thread, Reply: number, Target: reply.Author, Active: enabled, Updated: time.Now().UnixMilli()}
	first, changed, err := opsolis.SetForumEdge(ctx, edge)
	if err != nil {
		return nil, err
	}
	updated := new(papi.UpdatedData)
	if changed {
		delta := int32(-1)
		if enabled {
			delta = 1
		}
		if err := opsolis.AdjustForumReplyLikes(ctx, thread, number, delta); err != nil {
			return nil, err
		}
	}
	if enabled && first {
		if err := incrementForumCount(ctx, suid, true, updated); err != nil {
			return nil, err
		}
	}
	return viber.NewCommonResponse(updated), nil
}
func pin(ctx context.Context, suid, thread string, active bool) (*papi.CommonResponse, error) {
	if thread == "" {
		return nil, viber.InvalidArgumentf("missing thread")
	}
	if _, err := opsolis.ForumThread(ctx, thread); err != nil {
		return nil, err
	}
	edge := &smodel.ForumEdge{ID: opsolis.EdgeKey(suid, "pin", thread), Owner: suid, Kind: "pin", ThreadID: thread, Active: active, Updated: time.Now().UnixMilli()}
	_, _, err := opsolis.SetForumEdge(ctx, edge)
	return viber.NewCommonResponse(nil), err
}
