package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (*ForumServer) UnbookmarkThread(ctx context.Context, r *papi.ForumUnbookmarkThreadRequest) (*papi.ForumUnbookmarkThreadResponse, error) {
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumUnbookmarkThreadResponse, error) {
		common, err := pin(ctx, suid, r.GetThreadId(), false)
		if err != nil {
			return nil, err
		}
		return &papi.ForumUnbookmarkThreadResponse{CommonResponse: common}, nil
	})
}
