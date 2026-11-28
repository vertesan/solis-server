package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*ForumServer) SendThreadReply(ctx context.Context, r *papi.ForumSendThreadReplyRequest) (*papi.ForumSendThreadReplyResponse, error) {
	if r.GetThreadId() == "" || !validText(r.GetReplyContent(), 2000) {
		return nil, viber.InvalidArgumentf("thread and reply required")
	}
	now := time.Now().UnixMilli()
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumSendThreadReplyResponse, error) {
		t, err := opsolis.ForumThread(ctx, r.ThreadId)
		if err != nil {
			return nil, err
		}
		set, err := settings(ctx)
		if err != nil {
			return nil, err
		}
		updated := new(papi.UpdatedData)
		if err := addReply(ctx, suid, t, r.ReplyContent, now, set, updated); err != nil {
			return nil, err
		}
		return &papi.ForumSendThreadReplyResponse{CommonResponse: viber.NewCommonResponse(updated)}, nil
	})
}
