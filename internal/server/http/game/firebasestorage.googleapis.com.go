package game

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"image/jpeg"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/server/http/internal/diver"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/jwto"
	"github.com/vertesan/solis-server/internal/utils/mcontext"

	"github.com/goccy/go-json"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const (
	firebaseStorageBucket             = "udc-idolypride"
	firebaseStorageContentType        = "image/jpeg"
	firebaseStorageProject            = "solis-firebase"
	firebaseStorageChunkSize          = "262144"
	firebaseStorageUploadActive       = "active"
	firebaseStorageUploadFinal        = "final"
	firebaseStorageTimeFormat         = "2006-01-02T15:04:05.000Z"
	photoUploadSessionDuration        = 24 * time.Hour
	photoUploadLeaseDuration          = time.Hour
	maximumPhotoPixels          int64 = 20_000_000
)

type firebaseStorageMetadataRequest struct {
	ContentType string `json:"contentType"`
}

type photoObjectName struct {
	Name         string
	PublicUserId string
	Filename     string
}

var PostPhoto fiber.Handler = func(c fiber.Ctx) error {
	name, err := parsePhotoObjectName(c.Query("name"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("parse photo upload name: %v", err))
	}
	if c.Query("uploadType") != "resumable" || c.Get("X-Goog-Upload-Protocol") != "resumable" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload protocol")
	}

	release, err := user.LockAccountFiles(c, name.PublicUserId)
	if err != nil {
		return err
	}
	defer release()
	userAuth, err := authenticatePhotoOwner(c, name.PublicUserId)
	if err != nil {
		return err
	}
	unlock := diver.LockPhotoObject(name.Name)
	defer unlock()

	uploadId := c.Query("upload_id")
	if uploadId == "" {
		return startPhotoUpload(c, name, userAuth)
	}
	return finalizePhotoUpload(c, name, userAuth, uploadId)
}

func startPhotoUpload(c fiber.Ctx, name *photoObjectName, userAuth *umodel.UserAuth) error {
	if c.Get("X-Goog-Upload-Command") != "start" || c.Query("upload_protocol") != "" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload command")
	}
	if c.Get("X-Goog-Upload-Header-Content-Type") != firebaseStorageContentType {
		return fiber.NewError(fiber.StatusBadRequest, "invalid photo content type")
	}

	request := &firebaseStorageMetadataRequest{}
	if err := json.Unmarshal(c.Body(), request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("decode photo upload metadata: %s", diver.JSONErrorDescription(err)))
	}
	if request.ContentType != firebaseStorageContentType {
		return fiber.NewError(fiber.StatusBadRequest, "photo upload metadata content type must be image/jpeg")
	}
	now := time.Now().UTC()
	if err := opuser.DeleteExpiredUserPhotoImageUploads(c, now); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("clean up expired photo upload sessions: %v", err))
	}

	uploadId, err := newFirebaseUploadID()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("create photo upload ID: %v", err))
	}
	expiresAt := now.Add(photoUploadSessionDuration)
	metadata := &umodel.UserPhotoImageMetadata{
		ID:                   name.Name,
		SUID:                 userAuth.ServerUserId,
		PublicUserId:         name.PublicUserId,
		UploadId:             uploadId,
		UploadState:          umodel.UserPhotoImageUploadActive,
		UploadStateUpdatedAt: now,
		UploadExpiresAt:      &expiresAt,
		Name:                 name.Name,
		Bucket:               firebaseStorageBucket,
		ContentType:          firebaseStorageContentType,
	}
	started, err := opuser.StartUserPhotoImageUpload(c, metadata, now.Add(-photoUploadLeaseDuration))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("persist photo upload session: %v", err))
	}
	if !started {
		existing, findErr := opuser.FindUserPhotoImageMetadata(c, name.Name)
		if findErr == nil && existing.SUID == userAuth.ServerUserId &&
			existing.PublicUserId == name.PublicUserId &&
			existing.UploadState == umodel.UserPhotoImageUploadActive {
			return sendPhotoUploadStart(c, name.Name, existing.UploadId)
		}
		if findErr != nil {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf("retrieve existing photo upload after unsuccessful start: %v", findErr))
		}
		return fiber.NewError(fiber.StatusConflict, "photo upload is being finalized")
	}
	return sendPhotoUploadStart(c, name.Name, uploadId)
}

func sendPhotoUploadStart(c fiber.Ctx, name, uploadId string) error {
	uploadURL := firebaseStorageUploadURL(name, uploadId)
	c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
	c.Set("X-GUploader-UploadID", uploadId)
	c.Set("X-Goog-Upload-Status", firebaseStorageUploadActive)
	c.Set("X-Goog-Upload-URL", uploadURL)
	c.Set("X-Goog-Upload-Control-URL", uploadURL)
	c.Set("X-Goog-Upload-Chunk-Granularity", firebaseStorageChunkSize)
	return c.Send(nil)
}

func finalizePhotoUpload(c fiber.Ctx, name *photoObjectName, userAuth *umodel.UserAuth, uploadId string) error {
	if c.Get("X-Goog-Upload-Command") != "upload, finalize" ||
		c.Get("X-Goog-Upload-Offset") != "0" ||
		c.Query("upload_protocol") != "resumable" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload finalization")
	}

	session, err := opuser.FindUserPhotoImageMetadata(c, name.Name)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return fiber.NewError(fiber.StatusBadRequest, "unknown upload session")
		}
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("retrieve photo upload session: %v", err))
	}
	if session.SUID != userAuth.ServerUserId || session.PublicUserId != name.PublicUserId || session.UploadId != uploadId {
		return fiber.NewError(fiber.StatusForbidden, "invalid upload session")
	}
	if session.UploadState == umodel.UserPhotoImageUploadFinalized {
		setFirebaseMetadataHeaders(c, uploadId, firebaseStorageUploadFinal)
		return c.JSON(session)
	}
	if session.UploadState != umodel.UserPhotoImageUploadActive {
		return fiber.NewError(fiber.StatusConflict, "upload is being finalized")
	}
	if session.UploadExpiresAt != nil && !session.UploadExpiresAt.After(time.Now()) {
		return fiber.NewError(fiber.StatusBadRequest, "upload session expired")
	}

	body := c.Body()
	if len(body) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "empty photo")
	}
	jpegConfig, err := jpeg.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("decode JPEG photo configuration: %v", err))
	}
	if jpegConfig.Width <= 0 || jpegConfig.Height <= 0 ||
		int64(jpegConfig.Width)*int64(jpegConfig.Height) > maximumPhotoPixels {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("invalid JPEG photo dimensions: %dx%d exceeds permitted dimensions", jpegConfig.Width, jpegConfig.Height))
	}

	finalizationId := uuid.NewString()
	claimTime := time.Now().UTC()
	claimExpiresAt := claimTime.Add(photoUploadSessionDuration)
	claimed, err := opuser.ClaimUserPhotoImageUpload(
		c,
		name.Name,
		userAuth.ServerUserId,
		uploadId,
		finalizationId,
		claimTime,
		claimExpiresAt,
	)
	if err != nil {
		current, findErr := opuser.FindUserPhotoImageMetadata(c, name.Name)
		if findErr == nil && current.SUID == userAuth.ServerUserId &&
			current.UploadId == uploadId && current.FinalizationId == finalizationId &&
			current.UploadState == umodel.UserPhotoImageUploadFinalizing {
			session = current
			claimed = true
		} else {
			if findErr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("claim photo upload session: %v; verify claim: %v", err, findErr))
			}
			return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("claim photo upload session: %v; stored session does not match the attempted claim", err))
		}
	}
	if !claimed {
		current, findErr := opuser.FindUserPhotoImageMetadata(c, name.Name)
		if findErr == nil && current.SUID == userAuth.ServerUserId && current.UploadId == uploadId &&
			current.UploadState == umodel.UserPhotoImageUploadFinalized {
			setFirebaseMetadataHeaders(c, uploadId, firebaseStorageUploadFinal)
			return c.JSON(current)
		}
		if findErr != nil {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf("retrieve photo upload after unsuccessful claim: %v", findErr))
		}
		return fiber.NewError(fiber.StatusConflict, "upload is no longer active")
	}
	session.FinalizationId = finalizationId
	session.UploadState = umodel.UserPhotoImageUploadFinalizing
	session.UploadStateUpdatedAt = claimTime
	session.UploadExpiresAt = &claimExpiresAt

	createdAt := time.Now().UTC().Truncate(time.Millisecond)
	metadata := completePhotoMetadata(session, name.Filename, body, createdAt)
	photoPath := photoImagePath(name)
	publication, err := diver.PublishPhotoImage(photoPath, body, createdAt)
	if err != nil {
		releasePhotoUpload(c, session)
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("store photo image: %v", err))
	}

	completed, err := opuser.CompleteUserPhotoImageUpload(c, metadata)
	if err != nil || !completed {
		current, findErr := opuser.FindUserPhotoImageMetadata(c, name.Name)
		if findErr == nil && samePublishedPhoto(current, metadata) {
			if cleanupErr := publication.Commit(); cleanupErr != nil {
				mcontext.GetLogger(c).Errorw("failed to remove previous photo image", "error", cleanupErr)
			}
			setFirebaseMetadataHeaders(c, uploadId, firebaseStorageUploadFinal)
			return c.JSON(current)
		}
		if err == nil {
			err = errors.New("photo metadata completion did not update the upload session")
		}
		if findErr == nil && current.SUID == session.SUID && current.UploadId == session.UploadId &&
			current.FinalizationId == session.FinalizationId &&
			current.UploadState == umodel.UserPhotoImageUploadFinalizing {
			rollbackErr := publication.Rollback()
			if rollbackErr == nil {
				releasePhotoUpload(c, session)
				return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata remained uncommitted; image publication rolled back: %v", err))
			}
			return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata remained uncommitted: %v; roll back image publication: %v", err, rollbackErr))
		} else if errors.Is(findErr, mongo.ErrNoDocuments) {
			rollbackErr := publication.Rollback()
			if rollbackErr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata disappeared during finalization: %v; roll back image publication: %v", err, rollbackErr))
			}
			return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata disappeared during finalization; image publication rolled back: %v", err))
		} else {
			// A failed MongoDB write can have committed remotely. Preserve the
			// published bytes whenever the outcome cannot be proven uncommitted.
			if findErr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata finalization outcome is ambiguous; preserving published image: %v; verify finalization: %v", err, findErr))
			}
			return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("photo metadata finalization outcome is ambiguous; preserving published image: %v; stored session no longer matches finalization", err))
		}
	}
	if cleanupErr := publication.Commit(); cleanupErr != nil {
		mcontext.GetLogger(c).Errorw("failed to remove previous photo image", "error", cleanupErr)
	}

	setFirebaseMetadataHeaders(c, uploadId, firebaseStorageUploadFinal)
	return c.JSON(metadata)
}

var GetPhoto fiber.Handler = func(c fiber.Ctx) error {
	decodedName, err := url.PathUnescape(c.Params("*"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("decode photo download name: %v", err))
	}
	name, err := parsePhotoObjectName(decodedName)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("parse photo download name: %v", err))
	}
	responseType := c.Query("alt")
	if responseType != "" && responseType != "media" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid alternate response type")
	}
	var userAuth *umodel.UserAuth
	if responseType == "" {
		userAuth, err = authenticatePhotoReader(c)
		if err != nil {
			return err
		}
	}
	unlock := diver.LockPhotoObject(name.Name)
	defer unlock()

	metadata, err := opuser.FindUserPhotoImageMetadata(c, name.Name)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return fiber.NewError(fiber.StatusNotFound, "photo not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("retrieve photo metadata: %v", err))
	}
	if metadata.Generation == "" {
		return fiber.NewError(fiber.StatusNotFound, "photo not found")
	}

	if metadata.PublicUserId != name.PublicUserId {
		return fiber.ErrForbidden
	}
	if responseType == "media" {
		token := c.Query("token")
		if token == "" || metadata.DownloadTokens == "" {
			return fiber.ErrForbidden
		}
		if !hmac.Equal([]byte(token), []byte(metadata.DownloadTokens)) {
			if !hmac.Equal([]byte(token), []byte(metadata.SharedDownloadToken())) {
				return fiber.ErrForbidden
			}
			allowed, err := opuser.IsSocialPhotoShared(c, metadata.SUID, name.PublicUserId, name.Filename)
			if err != nil {
				return err
			}
			if !allowed {
				return fiber.ErrForbidden
			}
			metadata.DownloadTokens = token
		}
		return sendPhotoImage(c, name, metadata)
	}
	if userAuth.ServerUserId != metadata.SUID {
		allowed, err := opuser.IsSocialPhotoShared(c, metadata.SUID, name.PublicUserId, name.Filename)
		if err != nil {
			return err
		}
		if !allowed || metadata.DownloadTokens == "" {
			return fiber.ErrForbidden
		}
		metadata.DownloadTokens = metadata.SharedDownloadToken()
	}

	uploadId, err := newFirebaseUploadID()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("create photo metadata request ID: %v", err))
	}
	setFirebaseMetadataHeaders(c, uploadId, "")
	return c.JSON(metadata)
}

func authenticatePhotoOwner(c fiber.Ctx, publicUserId string) (*umodel.UserAuth, error) {
	user, err := authenticatePhotoReader(c)
	if err != nil {
		return nil, err
	}
	if user.PublicUserId != publicUserId {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "photo owner mismatch")
	}
	return user, nil
}

func authenticatePhotoReader(c fiber.Ctx) (*umodel.UserAuth, error) {
	parts := strings.Fields(c.Get(fiber.HeaderAuthorization))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Firebase") || parts[1] == "" {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "invalid Firebase authorization")
	}
	_, claims, err := jwto.ParseRS256Token(parts[1])
	if err != nil {
		return nil, fiber.NewError(fiber.StatusUnauthorized, fmt.Sprintf("parse Firebase authorization token: %v", err))
	}

	issuer, issuerErr := claims.GetIssuer()
	audience, audienceErr := claims.GetAudience()
	subject, subjectErr := claims.GetSubject()
	userId, userIdOK := (*claims)["user_id"].(string)
	tokenPublicUserId, publicUserIdOK := (*claims)["puid"].(string)
	if issuerErr != nil || issuer != "https://securetoken.google.com/"+firebaseStorageProject ||
		audienceErr != nil || !containsString(audience, firebaseStorageProject) ||
		subjectErr != nil || subject == "" || subject != userId || !userIdOK ||
		!publicUserIdOK || tokenPublicUserId == "" {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "invalid Firebase token claims")
	}

	userAuth, err := opuser.GetUserAuthByFirebaseId(c, userId)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusUnauthorized, fmt.Sprintf("retrieve photo owner by Firebase identity: %v", err))
	}
	if userAuth.PublicUserId != tokenPublicUserId {
		return nil, fiber.NewError(fiber.StatusForbidden, "photo owner mismatch")
	}
	return userAuth, nil
}

func parsePhotoObjectName(name string) (*photoObjectName, error) {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || parts[0] != "Photo" || !isPublicUserId(parts[1]) || !isPhotoFilename(parts[2]) {
		return nil, errors.New("invalid photo object name")
	}
	return &photoObjectName{Name: name, PublicUserId: parts[1], Filename: parts[2]}, nil
}

func isPublicUserId(value string) bool {
	if len(value) != 8 {
		return false
	}
	for i := range len(value) {
		if (value[i] < 'A' || value[i] > 'Z') && (value[i] < '0' || value[i] > '9') {
			return false
		}
	}
	return true
}

func isPhotoFilename(value string) bool {
	// Keep room for the .jpg suffix on filesystems with a 255-byte segment limit.
	if value == "" || value == "." || value == ".." || len(value) > 251 {
		return false
	}
	for i := range len(value) {
		character := value[i]
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' || character == '.' || character == '~' {
			continue
		}
		return false
	}
	return true
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func firebaseStorageUploadURL(name, uploadId string) string {
	query := url.Values{
		"name":            []string{name},
		"uploadType":      []string{"resumable"},
		"upload_id":       []string{uploadId},
		"upload_protocol": []string{"resumable"},
	}
	return "https://firebasestorage.googleapis.com/v0/b/" + firebaseStorageBucket + "/o?" + query.Encode()
}

func newFirebaseUploadID() (string, error) {
	buffer := make([]byte, 72)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return "AJjja9" + base64.RawURLEncoding.EncodeToString(buffer), nil
}

func completePhotoMetadata(
	session *umodel.UserPhotoImageMetadata,
	filename string,
	body []byte,
	createdAt time.Time,
) *umodel.UserPhotoImageMetadata {
	md5Digest := md5.Sum(body)
	crc32Digest := crc32.Checksum(body, crc32.MakeTable(crc32.Castagnoli))
	crc32Bytes := make([]byte, 4)
	binary.BigEndian.PutUint32(crc32Bytes, crc32Digest)

	metadata := *session
	metadata.UploadState = umodel.UserPhotoImageUploadFinalized
	metadata.UploadStateUpdatedAt = createdAt
	metadata.UploadExpiresAt = nil
	generation := createdAt.UnixMicro()
	if previous, err := strconv.ParseInt(session.Generation, 10, 64); err == nil && generation <= previous {
		generation = previous + 1
	}
	metadata.Generation = strconv.FormatInt(generation, 10)
	metadata.Metageneration = "1"
	metadata.TimeCreated = createdAt.Format(firebaseStorageTimeFormat)
	metadata.Updated = metadata.TimeCreated
	metadata.StorageClass = "REGIONAL"
	metadata.Size = strconv.Itoa(len(body))
	metadata.MD5Hash = base64.StdEncoding.EncodeToString(md5Digest[:])
	metadata.ContentEncoding = "identity"
	metadata.ContentDisposition = "inline; filename*=utf-8''" + filename
	metadata.CRC32C = base64.StdEncoding.EncodeToString(crc32Bytes)
	metadata.ETag = base64.StdEncoding.EncodeToString(md5Digest[:8])
	// Firebase derives GetDownloadURL from downloadTokens, not generation.
	// Rotate it for each newly published upload so metadata-only clients get a
	// fresh image URL. Finalize retries return the already-published metadata
	// above and do not come through here; pending uploads retain the old token.
	metadata.DownloadTokens = uuid.NewString()
	return &metadata
}

func photoImagePath(name *photoObjectName) string {
	return filepath.Join(config.GetResourceDir(), "Photo", name.PublicUserId, name.Filename+".jpg")
}

func releasePhotoUpload(c fiber.Ctx, session *umodel.UserPhotoImageMetadata) {
	now := time.Now().UTC()
	expiresAt := now.Add(photoUploadSessionDuration)
	released, err := opuser.ReleaseUserPhotoImageUpload(
		c,
		session.Name,
		session.SUID,
		session.UploadId,
		session.FinalizationId,
		now,
		expiresAt,
	)
	if err != nil {
		mcontext.GetLogger(c).Errorw("failed to release photo upload session", "error", err)
	} else if !released {
		mcontext.GetLogger(c).Warn("photo upload session was no longer owned while releasing it")
	}
}

func samePublishedPhoto(current, expected *umodel.UserPhotoImageMetadata) bool {
	return current.UploadState == umodel.UserPhotoImageUploadFinalized &&
		current.ID == expected.ID && current.SUID == expected.SUID &&
		current.UploadId == expected.UploadId && current.FinalizationId == expected.FinalizationId &&
		current.Generation == expected.Generation && current.Size == expected.Size &&
		current.MD5Hash == expected.MD5Hash && current.CRC32C == expected.CRC32C &&
		current.DownloadTokens == expected.DownloadTokens
}

func setFirebaseMetadataHeaders(c fiber.Ctx, uploadId, status string) {
	c.Set(fiber.HeaderContentType, "application/json; charset=UTF-8")
	c.Set("X-GUploader-UploadID", uploadId)
	if status != "" {
		c.Set("X-Goog-Upload-Status", status)
	}
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Access-Control-Expose-Headers", "Content-Range, X-Firebase-Storage-XSRF")
	c.Set("Access-Control-Allow-Origin", "*")
	c.Set(fiber.HeaderCacheControl, "private, max-age=0")
	c.Set(fiber.HeaderExpires, time.Now().UTC().Format(http.TimeFormat))
}

func sendPhotoImage(c fiber.Ctx, name *photoObjectName, metadata *umodel.UserPhotoImageMetadata) error {
	md5Digest, err := base64.StdEncoding.DecodeString(metadata.MD5Hash)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("decode stored photo MD5 metadata: %v", err))
	}
	if len(md5Digest) != md5.Size {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("invalid stored photo MD5 length: got %d bytes, want %d", len(md5Digest), md5.Size))
	}
	createdAt, err := time.Parse(firebaseStorageTimeFormat, metadata.TimeCreated)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("parse stored photo creation time: %v", err))
	}

	c.Set(fiber.HeaderContentType, metadata.ContentType)
	requestId, err := newFirebaseUploadID()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("create photo download request ID: %v", err))
	}
	c.Set("X-GUploader-UploadID", requestId)
	c.Set(fiber.HeaderExpires, time.Now().UTC().Format(http.TimeFormat))
	c.Set(fiber.HeaderCacheControl, "private, no-cache, max-age=0")
	c.Set(fiber.HeaderLastModified, createdAt.Format(http.TimeFormat))
	c.Set(fiber.HeaderETag, `"`+hex.EncodeToString(md5Digest)+`"`)
	c.Set("x-goog-generation", metadata.Generation)
	c.Set("x-goog-metageneration", metadata.Metageneration)
	c.Set("x-goog-stored-content-encoding", metadata.ContentEncoding)
	c.Set("x-goog-stored-content-length", metadata.Size)
	c.Set("x-goog-meta-firebaseStorageDownloadTokens", metadata.DownloadTokens)
	c.Set(fiber.HeaderContentDisposition, metadata.ContentDisposition)
	c.Append("x-goog-hash", "crc32c="+metadata.CRC32C)
	c.Append("x-goog-hash", "md5="+metadata.MD5Hash)
	c.Set("x-goog-storage-class", metadata.StorageClass)
	// Replacements can share the same whole-second Last-Modified timestamp.
	// Only the content ETag can reliably validate mutable photo URLs. Also keep
	// SendFile from returning a date-based 304 after an ETag mismatch.
	modifiedSince := strings.Clone(c.Get(fiber.HeaderIfModifiedSince))
	c.Request().Header.Del(fiber.HeaderIfModifiedSince)
	if modifiedSince != "" {
		defer c.Request().Header.Set(fiber.HeaderIfModifiedSince, modifiedSince)
	}
	if c.Fresh() {
		return c.Status(fiber.StatusNotModified).Send(nil)
	}
	if err := c.SendFile(photoImagePath(name), fiber.SendFile{ByteRange: true, CacheDuration: -1}); err != nil {
		return fmt.Errorf("send photo image %q: %w", name.Name, err)
	}
	return nil
}
