package photo

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *PhotoServer) GetImageURL(
	ctx context.Context,
	req *papi.PhotoGetImageUrlRequest,
) (*papi.PhotoGetImageUrlResponse, error) {
	if req.GetType() != penum.PhotoImageRequestType_PhotoImageRequestType_Original &&
		req.GetType() != penum.PhotoImageRequestType_PhotoImageRequestType_Thumbnail &&
		req.GetType() != penum.PhotoImageRequestType_PhotoImageRequestType_Both {
		return nil, viber.InvalidArgumentf("unsupported photo image request type")
	}

	suid := viber.GetSuid(ctx).String()
	public, err := opuser.FindUserPublic(ctx, suid)
	if err != nil {
		return nil, viber.GameplayError(err)
	}

	names := map[string]string{}
	var lookupNames []string
	for _, id := range req.GetAssetIds() {
		if !isPhotoAssetID(id) {
			return nil, viber.InvalidArgumentf("invalid photo assetId %q", id)
		}
		if _, seen := names[id]; seen {
			continue
		}
		name := photoObjectPrefix + "/" + public.PublicUserId + "/" + id
		names[id] = name
		lookupNames = append(lookupNames, name)
		if req.Type != penum.PhotoImageRequestType_PhotoImageRequestType_Original {
			lookupNames = append(lookupNames, name+"_t")
		}
	}
	metadataByName := map[string]*umodel.UserPhotoImageMetadata{}
	for batch := range slices.Chunk(lookupNames, 256) {
		entries, err := opuser.FindFinalizedUserPhotoImageMetadataByNames(ctx, suid, batch)
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		for _, entry := range entries {
			if entry.Generation != "" && entry.PublicUserId == public.PublicUserId {
				metadataByName[entry.Name] = entry
			}
		}
	}
	// Prioritize the caller's object when accounts use the same asset ID;
	// resolve foreign owners only through their opt-in public surfaces.
	var missing []string
	for id, name := range names {
		if metadataByName[name] == nil && metadataByName[name+"_t"] == nil {
			missing = append(missing, id)
		}
	}
	shared, err := opuser.SharedPhotoImages(ctx, missing)
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	for id, other := range shared {
		if other.Original == nil && other.Thumbnail == nil {
			continue
		}
		names[id] = other.Name
		metadataByName[other.Name] = other.Original
		metadataByName[other.Name+"_t"] = other.Thumbnail
	}

	urls := make([]*papi.PhotoImageUrl, 0, len(req.AssetIds))
	for _, id := range req.AssetIds {
		name := names[id]
		downloadURL := photoFirebaseDownloadURL(name, metadataByName[name])
		thumbnailURL := downloadURL
		if thumbnail := metadataByName[name+"_t"]; thumbnail != nil {
			thumbnailURL = photoFirebaseDownloadURL(thumbnail.Name, thumbnail)
		}
		// Older single-image photos have no separately uploaded thumbnail.
		// Retain their original-image fallback until a published _t exists.
		entry := &papi.PhotoImageUrl{AssetId: id}
		switch req.GetType() {
		case penum.PhotoImageRequestType_PhotoImageRequestType_Original:
			entry.OrigUrl = downloadURL
		case penum.PhotoImageRequestType_PhotoImageRequestType_Thumbnail:
			entry.TmbUrl = thumbnailURL
		case penum.PhotoImageRequestType_PhotoImageRequestType_Both:
			entry.OrigUrl = downloadURL
			entry.TmbUrl = thumbnailURL
		}
		urls = append(urls, entry)
	}
	return &papi.PhotoGetImageUrlResponse{UrlList: urls}, nil
}

const (
	photoFirebaseBucket = "udc-idolypride"
	photoObjectPrefix   = "Photo"
)

func photoFirebaseDownloadURL(name string, metadata *umodel.UserPhotoImageMetadata) string {
	query := url.Values{"alt": []string{"media"}}
	if metadata != nil && metadata.DownloadTokens != "" {
		query.Set("token", metadata.DownloadTokens)
	}
	if metadata != nil && metadata.Generation != "" {
		// Also make the published generation explicit for clients that obtain
		// image URLs through this RPC instead of Firebase metadata directly.
		query.Set("v", metadata.Generation)
	}
	return "https://firebasestorage.googleapis.com/v0/b/" + photoFirebaseBucket + "/o/" + url.PathEscape(name) + "?" + query.Encode()
}

func isPhotoAssetID(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 251 {
		return false
	}
	for index := range len(value) {
		character := value[index]
		if character >= 'a' && character <= 'z' ||
			character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' ||
			strings.ContainsRune("-_.~", rune(character)) {
			continue
		}
		return false
	}
	return true
}
