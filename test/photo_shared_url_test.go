package test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPublishedPhotoImageURLScenario(t *testing.T) {
	setupTestUser(t)
	owner, pid, _ := socialTestAccount(t)
	asset := uuid.NewString()
	photoID := uuid.NewString()
	ctx := t.Context()
	dir := filepath.Join(config.GetResourceDir(), "Photo", pid)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte("published test image")
	digest := md5.Sum(body)
	for _, suffix := range []string{"", "_t"} {
		if err := os.WriteFile(filepath.Join(dir, asset+suffix+".jpg"), body, 0600); err != nil {
			t.Fatal(err)
		}

		name := "Photo/" + pid + "/" + asset + suffix
		meta := &umodel.UserPhotoImageMetadata{ID: name, Name: name, SUID: owner, PublicUserId: pid, Generation: "123", MD5Hash: base64.StdEncoding.EncodeToString(digest[:]), TimeCreated: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), ContentType: "image/jpeg", Size: strconv.Itoa(len(body)), DownloadTokens: "private-token" + suffix, UploadState: umodel.UserPhotoImageUploadFinalized}
		if err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
			return mongo.SessionFromContext(ctx).Client().Database("user").Collection(uname.UserPhotoImageMetadata).InsertOne(ctx, meta)
		}); err != nil {
			t.Fatal(err)
		}
	}
	photo := &ptransaction.UserPhoto{PhotoId: photoID, AssetId: asset, ImageType: penum.PhotoImageType_PhotoImageType_User}
	if err := opuser.UpsertUserPhoto(ctx, owner, photo); err != nil {
		t.Fatal(err)
	}
	profile, err := opuser.FindUserProfile(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	client := papi.NewPhotoClient(testConfig.GrpcConn)
	read := func() *papi.PhotoImageUrl {
		r := profileCall(t, client.GetImageURL, &papi.PhotoGetImageUrlRequest{AssetIds: []string{asset}, Type: penum.PhotoImageRequestType_PhotoImageRequestType_Both})
		if len(r.UrlList) != 1 {
			t.Fatal("missing URL result")
		}
		return r.UrlList[0]
	}
	if strings.Contains(read().OrigUrl, pid) {
		t.Fatal("unpublished photo leaked a foreign URL")
	}
	profile.BackgroundType = penum.ProfileBackgroundType_ProfileBackgroundType_Photo
	profile.FavoritePhotoId = photoID
	if err := opuser.UpsertUserProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}
	result := read()
	var links []string
	for suffix, raw := range map[string]string{"": result.OrigUrl, "_t": result.TmbUrl} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		download := testConfig.HttpUrl + u.RequestURI()
		links = append(links, download)
		delivered, err := testConfig.HttpClient.Get(download)
		if err != nil || delivered.StatusCode() != 200 || !bytes.Equal(delivered.Body(), body) {
			t.Fatalf("published %s media unavailable: %v", suffix, err)
		}
		name := "Photo/" + pid + "/" + asset + suffix
		meta, err := opuser.FindUserPhotoImageMetadata(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(u.Path, name) || u.Query().Get("token") != meta.SharedDownloadToken() || u.Query().Get("token") == meta.DownloadTokens {
			t.Fatal("incorrect owner or token for public photo")
		}
		visible, err := opuser.IsSocialPhotoShared(ctx, owner, pid, asset+suffix)
		if err != nil || !visible {
			t.Fatalf("published object unavailable: %v", err)
		}
	}
	profile.FavoritePhotoId = ""
	profile.BackgroundType = penum.ProfileBackgroundType_ProfileBackgroundType_Default
	if err := opuser.UpsertUserProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		revoked, err := testConfig.HttpClient.Get(link)
		if err != nil || revoked.StatusCode() != 403 {
			t.Fatalf("published capability survived unpublishing: %v", err)
		}
	}
	if strings.Contains(read().OrigUrl, pid) {
		t.Fatal("unpublished photo still returned a foreign URL")
	}
}
