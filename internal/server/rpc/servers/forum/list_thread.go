package forum

import (
	"cmp"
	"context"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"slices"
	"time"
)

func (*ForumServer) ListThread(ctx context.Context, _ *papi.Empty) (*papi.ForumListThreadResponse, error) {
	return forumRequest(ctx, false, func(ctx context.Context, suid string) (*papi.ForumListThreadResponse, error) {
		pins, err := opsolis.ForumBookmarks(ctx, suid, threadPage)
		if err != nil {
			return nil, err
		}
		rows, err := opsolis.ForumThreads(ctx, nil, threadPage)
		if err != nil {
			return nil, err
		}
		pinned, err := opsolis.ForumThreads(ctx, pins, threadPage)
		if err != nil {
			return nil, err
		}
		byID := map[string]*smodel.ForumThread{}
		for _, r := range rows {
			byID[r.ID] = r
		}
		for _, r := range pinned {
			byID[r.ID] = r
		}
		keys := make([]string, 0, len(byID)*2)
		for _, r := range byID {
			keys = append(keys, opsolis.EdgeKey(suid, "block", r.Author), opsolis.EdgeKey(suid, "pin", r.ID))
		}
		edges, err := opsolis.ForumEdges(ctx, keys)
		if err != nil {
			return nil, err
		}
		now := time.Now().UnixMilli()
		res := &papi.ForumListThreadResponse{CommonResponse: viber.NewCommonResponse(nil)}
		for _, r := range byID {
			if edges[opsolis.EdgeKey(suid, "block", r.Author)] != nil {
				continue
			}
			res.Threads = append(res.Threads, threadView(r, edges[opsolis.EdgeKey(suid, "pin", r.ID)] != nil, now))
		}
		slices.SortFunc(res.Threads, func(a, b *papi.ForumThreadInfo) int {
			return cmp.Or(cmp.Compare(b.LastUpdatedTime, a.LastUpdatedTime), cmp.Compare(a.Id, b.Id))
		})
		return res, nil
	})
}
