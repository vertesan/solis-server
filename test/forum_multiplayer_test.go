package test

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

func TestForumMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	forum := papi.NewForumClient(testConfig.GrpcConn)
	authorID, pid, authorCtx := socialTestAccount(t)
	profileReject(t, codes.PermissionDenied, forum.ListThread, &papi.Empty{})
	area, err := opmaster.FindArea(t.Context(), "area-main-025")
	if err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{testConfig.TestUserSuid, authorID} {
		if err := opuser.UpsertUserArea(t.Context(), sid, &ptransaction.UserArea{AreaId: area.Id, ClearQuestCount: int32(len(area.QuestIds)), LastClearedTime: time.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	opened, err := forum.CreateThread(authorCtx, &papi.ForumCreateThreadRequest{Title: "テスト", FirstReplyContent: "first"})
	if err != nil {
		t.Fatal(err)
	}
	thread := opened.ThreadId
	if _, err := forum.CreateThread(authorCtx, &papi.ForumCreateThreadRequest{Title: "repeat", FirstReplyContent: "repeat"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("creation cooldown did not apply: %v", err)
	}
	t.Cleanup(func() {
		err := transaction.WithTransaction(context.Background(), func(ctx context.Context) (any, error) {
			db := mongo.SessionFromContext(ctx).Client().Database("solis")
			for _, c := range []string{sname.ForumReply, sname.ForumEdge} {
				if _, err := db.Collection(c).DeleteMany(ctx, bson.M{"threadId": thread}); err != nil {
					return nil, err
				}
			}
			_, err := db.Collection(sname.ForumThread).DeleteOne(ctx, bson.M{"_id": thread})
			return nil, err
		})
		if err != nil {
			t.Error(err)
		}
	})
	profileCall(t, forum.SendThreadReply, &papi.ForumSendThreadReplyRequest{ThreadId: thread, ReplyContent: "second"})
	profileCall(t, forum.BookmarkThread, &papi.ForumBookmarkThreadRequest{ThreadId: thread})
	like := &papi.ForumLikeReplyRequest{ThreadId: thread, ReplyId: 1}
	profileCall(t, forum.LikeReply, like)
	profileCall(t, forum.LikeReply, like)
	page := func(typ penum.ForumListReplyRequestType, id int32) *papi.ForumListThreadReplyResponse {
		return profileCall(t, forum.ListThreadReply, &papi.ForumListThreadReplyRequest{ThreadId: thread, RequestType: typ, ReplyId: id})
	}
	oldest := page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Oldest, 0)
	if len(oldest.ThreadReplies) != 2 || oldest.ThreadReplies[0].LikeCount != 1 || !oldest.ThreadReplies[0].IsLiked || !oldest.Thread.IsBookmarked || oldest.Thread.ReplyCount != 2 {
		t.Fatal("unexpected thread or like state")
	}
	newer := page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Newer, 1)
	if len(newer.ThreadReplies) != 1 || newer.ThreadReplies[0].Content != "second" {
		t.Fatal("newer cursor did not return only next message")
	}
	profileCall(t, forum.DislikeReply, &papi.ForumDislikeReplyRequest{ThreadId: thread, ReplyId: 1})
	profileCall(t, forum.LikeReply, like)
	count, err := opuser.FindUserTotalCount(t.Context(), testConfig.TestUserSuid)
	if err != nil || count.ForumLikeCount != 1 {
		t.Fatalf("re-liking duplicated mission progress: %v", err)
	}
	selfLike := &papi.ForumLikeReplyRequest{ThreadId: thread, ReplyId: 2}
	profileCall(t, forum.LikeReply, selfLike)
	profileCall(t, forum.LikeReply, selfLike)
	own := page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Newer, 1).GetThreadReplies()
	if len(own) != 1 || !own[0].IsLiked || own[0].LikeCount != 1 {
		t.Fatal("own reply did not retain exactly one like")
	}
	profileCall(t, forum.DislikeReply, &papi.ForumDislikeReplyRequest{ThreadId: thread, ReplyId: 2})
	own = page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Newer, 1).GetThreadReplies()
	if len(own) != 1 || own[0].IsLiked || own[0].LikeCount != 0 {
		t.Fatal("own reply remained liked after removing the like")
	}
	profileCall(t, forum.LikeReply, selfLike)
	count, err = opuser.FindUserTotalCount(t.Context(), testConfig.TestUserSuid)
	if err != nil || count.GetForumLikeCount() != 2 {
		t.Fatalf("own reply did not count exactly once toward forum likes: %v", err)
	}
	profileCall(t, forum.UnbookmarkThread, &papi.ForumUnbookmarkThreadRequest{ThreadId: thread})
	profileCall(t, forum.BlockUser, &papi.ForumBlockUserRequest{UserId: pid})
	masked := page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Oldest, 0)
	if !masked.ThreadReplies[0].IsBlocked || masked.ThreadReplies[0].Content != "" || masked.Thread.IsBookmarked {
		t.Fatal("blocked content or removed pin was visible")
	}
	if err := user.DeleteUser(t.Context(), authorID); err != nil {
		t.Fatal(err)
	}
	final := page(penum.ForumListReplyRequestType_ForumListReplyRequestType_Oldest, 0)
	if !final.ThreadReplies[0].IsDeleted || final.ThreadReplies[0].UserId != "" || final.ThreadReplies[0].Content != "" || final.ThreadReplies[1].Content != "second" {
		t.Fatal("deleting thread author corrupted the remaining conversation")
	}
}
