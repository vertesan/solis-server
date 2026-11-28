package forum

import (
	"context"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*ForumServer) CreateThread(ctx context.Context, r *papi.ForumCreateThreadRequest) (*papi.ForumCreateThreadResponse, error) {
	if !validText(r.GetTitle(), 120) || !validText(r.GetFirstReplyContent(), 2000) {
		return nil, viber.InvalidArgumentf("valid thread title and first reply required")
	}
	now := time.Now().UnixMilli()
	id := uuid.NewString()
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumCreateThreadResponse, error) {
		set, err := settings(ctx)
		if err != nil {
			return nil, err
		}
		u, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		if u.LastCreatedForumThreadDatetime > now-int64(set.ForumRestrictCreateThreadHours)*int64(time.Hour/time.Millisecond) {
			return nil, viber.FailedPreconditionf("thread creation cooldown")
		}
		u.LastCreatedForumThreadDatetime = now
		if err := opuser.UpsertUser(ctx, suid, u); err != nil {
			return nil, err
		}
		t := &smodel.ForumThread{ID: id, Title: r.Title, Author: suid, Created: now, Updated: now}
		if err := opsolis.NewForumThread(ctx, t); err != nil {
			return nil, err
		}
		updated := &papi.UpdatedData{User: u}
		if err := addReply(ctx, suid, t, r.FirstReplyContent, now, set, updated); err != nil {
			return nil, err
		}
		return &papi.ForumCreateThreadResponse{ThreadId: id, CommonResponse: viber.NewCommonResponse(updated)}, nil
	})
}
