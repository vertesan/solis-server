package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (*ForumServer) LikeReply(ctx context.Context, r *papi.ForumLikeReplyRequest) (*papi.ForumLikeReplyResponse, error) {
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumLikeReplyResponse, error) {
		common, err := setReplyLike(ctx, suid, r.GetThreadId(), r.GetReplyId(), true)
		if err != nil {
			return nil, err
		}
		return &papi.ForumLikeReplyResponse{CommonResponse: common}, nil
	})
}
