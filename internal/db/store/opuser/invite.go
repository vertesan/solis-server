package opuser

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func FindUserInvite(ctx context.Context, suid string) (*ptransaction.UserInvite, error) {
	return ucommon.FindOne[ptransaction.UserInvite](
		ctx,
		uname.UserInvite,
		bson.M{"SUID": suid},
	)
}

type InviteLink struct {
	Guest     string   `bson:"_id"`
	Host      string   `bson:"host"`
	InvitedAt int64    `bson:"invitedAt"`
	Received  []string `bson:"received"`
}

func InvitedBy(ctx context.Context, suid string) (*InviteLink, error) {
	r, err := ucommon.FindOne[InviteLink](ctx, uname.InviteLink, bson.M{"_id": suid})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	return r, err
}
func InvitedGuests(ctx context.Context, suid string) ([]*InviteLink, error) {
	return ucommon.FindAll[InviteLink](ctx, uname.InviteLink, bson.M{"host": suid}, options.Find().SetSort(bson.D{{Key: "invitedAt", Value: -1}}))
}
func SaveInviteLink(ctx context.Context, r *InviteLink) error {
	_, err := depot.User.Collection(uname.InviteLink).ReplaceOne(ctx, bson.M{"_id": r.Guest}, r, options.Replace().SetUpsert(true))
	return err
}
func DetachInvites(ctx context.Context, host string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := depot.User.Collection(uname.InviteLink).UpdateMany(ctx, bson.M{"host": host, "_id": bson.M{"$in": ids}}, bson.M{"$set": bson.M{"host": ""}})
	if err != nil {
		return err
	}
	_, err = depot.User.Collection(uname.User).UpdateMany(ctx, bson.M{"SUID": bson.M{"$in": ids}}, bson.M{"$set": bson.M{"inviteHostUserId": ""}})
	return err
}
func deleteInviteReferences(ctx context.Context, suid string) error {
	links, err := InvitedGuests(ctx, suid)
	if err != nil {
		return err
	}
	var ids []string
	for _, r := range links {
		ids = append(ids, r.Guest)
	}
	if err := DetachInvites(ctx, suid, ids); err != nil {
		return err
	}
	_, err = depot.User.Collection(uname.InviteLink).DeleteOne(ctx, bson.M{"_id": suid})
	return err
}
func EnsureUserInvite(ctx context.Context, suid, code string) (*ptransaction.UserInvite, error) {
	r, err := FindUserInvite(ctx, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		r = &ptransaction.UserInvite{}
	} else if err != nil {
		return nil, err
	}
	if r.InviteCode != code {
		r.InviteCode = code
		if err := SaveUserInvite(ctx, suid, r); err != nil {
			return nil, err
		}
	}
	return r, nil
}
func SaveUserInvite(ctx context.Context, suid string, r *ptransaction.UserInvite) error {
	return ucommon.UpsertOne(ctx, uname.UserInvite, bson.M{"SUID": suid}, &umodel.UserStruct[*ptransaction.UserInvite]{SUID: suid, Data: r})
}

func InviteAreaCounts(ctx context.Context, guests []string, main map[string]int) (map[string]int64, error) {
	counts := map[string]int64{}
	if len(guests) == 0 {
		return counts, nil
	}
	ids := make([]string, 0, len(main))
	for id := range main {
		ids = append(ids, id)
	}
	rows, err := socialRows[*ptransaction.UserArea](ctx, uname.UserArea, bson.M{"SUID": bson.M{"$in": guests}, "areaId": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		required := main[r.Data.AreaId]
		if required > 0 && int(r.Data.ClearQuestCount) >= required || required == 0 && r.Data.LastClearedTime > 0 {
			counts[r.SUID]++
		}
	}
	return counts, nil
}
