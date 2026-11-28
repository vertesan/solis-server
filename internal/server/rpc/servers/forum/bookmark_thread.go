package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (*ForumServer) BookmarkThread(ctx context.Context, r *papi.ForumBookmarkThreadRequest) (*papi.ForumBookmarkThreadResponse, error) {
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumBookmarkThreadResponse, error) {
		common, err := pin(ctx, suid, r.GetThreadId(), true)
		if err != nil {
			return nil, err
		}
		return &papi.ForumBookmarkThreadResponse{CommonResponse: common}, nil
	})
}
