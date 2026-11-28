package showcase

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"slices"
	"time"
)

const showcasePageSize = 30

func showcaseMonth(now time.Time) int {
	t := now.In(viber.JstLocation)
	return t.Year()*100 + int(t.Month())
}
func projectShowcases(ctx context.Context, viewer string, rows []*opuser.ShowcaseView) ([]*papi.ShowcaseInfo, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	owners := make([]string, 0, len(rows))
	for _, r := range rows {
		owners = append(owners, r.SUID)
	}
	profiles, err := viber.LoadPublicProfiles(ctx, owners)
	if err != nil {
		return nil, err
	}
	friends, err := opuser.FriendIDs(ctx, viewer, opuser.Friends)
	if err != nil {
		return nil, err
	}
	votes, err := opuser.ShowcaseVotes(ctx, viewer, owners, showcaseMonth(time.Now()))
	if err != nil {
		return nil, err
	}
	type key struct {
		id string
		n  int32
	}
	liked := make(map[key]bool, len(votes))
	for _, v := range votes {
		liked[key{v.To, v.Number}] = true
	}
	infos := make([]*papi.ShowcaseInfo, 0, len(rows))
	for _, r := range rows {
		if p := profiles[r.SUID]; p != nil {
			_, friend := slices.BinarySearch(friends, r.SUID)
			infos = append(infos, &papi.ShowcaseInfo{Showcase: r.Data, ProfileInfo: p, IsFriend: friend, IsLiked: liked[key{r.SUID, r.Data.Number}]})
		}
	}
	return infos, nil
}
func galleryRows(ctx context.Context, viewer string, friendsFirst bool) ([]*opuser.ShowcaseView, error) {
	var rows []*opuser.ShowcaseView
	var friends []string
	anchor := uuid.NewSHA1(uuid.NameSpaceOID, []byte(viewer+time.Now().UTC().Format("2006010215"))).String()
	if friendsFirst {
		var err error
		friends, err = opuser.FriendIDs(ctx, viewer, opuser.Friends)
		if err != nil {
			return nil, err
		}
		rows, err = opuser.RecommendedShowcases(ctx, viewer, anchor, friends, nil, showcasePageSize)
		if err != nil {
			return nil, err
		}
	}
	if len(rows) < showcasePageSize {
		others, err := opuser.RecommendedShowcases(ctx, viewer, anchor, nil, friends, int64(showcasePageSize-len(rows)))
		if err != nil {
			return nil, err
		}
		rows = append(rows, others...)
	}
	return rows, nil
}
func publicShowcaseOwner(ctx context.Context, id string) (string, error) {
	pub, err := opuser.FindSocialPublic(ctx, id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return pub.ServerUserId, nil
}
