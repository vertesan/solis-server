package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (*ForumServer) DislikeReply(ctx context.Context, r *papi.ForumDislikeReplyRequest) (*papi.ForumDislikeReplyResponse, error) {
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumDislikeReplyResponse, error) {
		common, err := setReplyLike(ctx, suid, r.GetThreadId(), r.GetReplyId(), false)
		if err != nil {
			return nil, err
		}
		return &papi.ForumDislikeReplyResponse{CommonResponse: common}, nil
	})
}
