package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"math"
	"time"
)

func (*ForumServer) ListThreadReply(ctx context.Context, r *papi.ForumListThreadReplyRequest) (*papi.ForumListThreadReplyResponse, error) {
	if r.GetThreadId() == "" || r.GetReplyId() < 0 {
		return nil, viber.InvalidArgumentf("invalid thread or reply cursor")
	}
	lo, hi := int32(1), int32(math.MaxInt32)
	var newest bool
	switch r.RequestType {
	case penum.ForumListReplyRequestType_ForumListReplyRequestType_Newest, penum.ForumListReplyRequestType_ForumListReplyRequestType_Unknown:
		newest = true
	case penum.ForumListReplyRequestType_ForumListReplyRequestType_Oldest:
	case penum.ForumListReplyRequestType_ForumListReplyRequestType_Newer:
		if r.ReplyId == math.MaxInt32 {
			return nil, viber.InvalidArgumentf("invalid reply cursor")
		}
		lo = r.ReplyId + 1
	case penum.ForumListReplyRequestType_ForumListReplyRequestType_Older:
		newest = true
		hi = r.ReplyId - 1
	case penum.ForumListReplyRequestType_ForumListReplyRequestType_Around:
		lo = max(1, r.ReplyId-replyPage/2)
	default:
		return nil, viber.InvalidArgumentf("unknown forum page type")
	}
	return forumRequest(ctx, false, func(ctx context.Context, suid string) (*papi.ForumListThreadReplyResponse, error) {
		t, err := opsolis.ForumThread(ctx, r.ThreadId)
		if err != nil {
			return nil, err
		}
		rows, err := opsolis.ForumReplyPage(ctx, t.ID, lo, hi, newest, replyPage)
		if err != nil {
			return nil, err
		}
		pinKey := opsolis.EdgeKey(suid, "pin", t.ID)
		keys := []string{pinKey, opsolis.EdgeKey(suid, "block", t.Author)}
		for _, v := range rows {
			keys = append(keys, opsolis.EdgeKey(suid, "like", opsolis.ForumReplyKey(t.ID, v.Number)), opsolis.EdgeKey(suid, "block", v.Author))
		}
		edges, err := opsolis.ForumEdges(ctx, keys)
		if err != nil {
			return nil, err
		}
		res := &papi.ForumListThreadReplyResponse{Thread: threadView(t, edges[pinKey] != nil, time.Now().UnixMilli()), CommonResponse: viber.NewCommonResponse(nil)}
		if edges[opsolis.EdgeKey(suid, "block", t.Author)] != nil {
			res.Thread.Title = ""
		}
		for _, v := range rows {
			blocked := edges[opsolis.EdgeKey(suid, "block", v.Author)] != nil
			reply := &papi.ForumThreadReplyInfo{Id: v.Number, ThreadId: t.ID, RepliedTime: v.Created, LikeCount: v.Likes, IsLiked: edges[opsolis.EdgeKey(suid, "like", opsolis.ForumReplyKey(t.ID, v.Number))] != nil, IsDeleted: v.Deleted, IsBlocked: blocked}
			if !v.Deleted && !blocked {
				reply.UserId = v.PublicID
				reply.UserName = v.Name
				reply.Content = v.Content
			}
			res.ThreadReplies = append(res.ThreadReplies, reply)
		}
		return res, nil
	})
}
