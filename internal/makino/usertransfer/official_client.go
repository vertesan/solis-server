package usertransfer

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/codec"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const officialAPIHost = "api.game-idolypride.jp"
const officialCredentialLimit = 1 << 20
const officialResponseLimit = 64 << 20

// OfficialSnapshot intentionally excludes authentication tokens. It is a
// minimal account snapshot, not a complete copy of official server state.
type OfficialSnapshot struct {
	AppVersion    string                   `json:"appVersion" yaml:"appVersion"`
	MasterVersion string                   `json:"masterVersion" yaml:"masterVersion"`
	Platform      string                   `json:"platform" yaml:"platform"`
	CapturedAt    time.Time                `json:"capturedAt" yaml:"capturedAt"`
	UserPublic    *ptransaction.UserPublic `json:"userPublic" yaml:"userPublic"`
	UserGet       *papi.UserGetResponse    `json:"userGet" yaml:"userGet"`
	HomeEnter     *papi.HomeEnterResponse  `json:"homeEnter" yaml:"homeEnter"`
}

type OfficialExportOptions struct {
	CredentialFile string
	AppVersion     string
	MasterVersion  string
	Platform       string
	FirebaseAPIKey string

	// Optional dependency injection for offline tests. The CLI never overrides
	// these: real requests always use the fixed hosts and verified TLS below.
	GRPCConn      grpc.ClientConnInterface
	HTTPTransport http.RoundTripper
}

type officialCredential struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	UserID       string `json:"user_id"`
	ProjectID    string `json:"project_id"`
}

type officialClaims struct {
	Issuer    string `json:"iss"`
	Audience  string `json:"aud"`
	UserID    string `json:"user_id"`
	Subject   string `json:"sub"`
	PublicID  string `json:"puid"`
	ExpiresAt int64  `json:"exp"`
}

// ExportOfficial makes at most one Firebase refresh request, followed by exactly
// Auth/Login, Home/Enter and User/Get. User/Get is last so Home/Enter's automatic
// state changes are reflected in the snapshot. No retries or reward APIs run.
func ExportOfficial(ctx context.Context, options OfficialExportOptions) (*OfficialSnapshot, error) {
	for name, value := range map[string]string{"app version": options.AppVersion, "master version": options.MasterVersion, "platform": options.Platform} {
		if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`).MatchString(value) {
			return nil, fmt.Errorf("official export requires a valid %s", name)
		}
	}
	credential, claims, err := readOfficialCredential(options.CredentialFile)
	if err != nil {
		return nil, err
	}
	if claims.ExpiresAt <= time.Now().Add(30*time.Second).Unix() {
		credential, err = refreshOfficialCredential(ctx, options, credential)
		if err != nil {
			return nil, err
		}
		claims, err = inspectOfficialToken(credential.IDToken, credential.UserID)
		if err != nil || claims.ExpiresAt <= time.Now().Unix() {
			return nil, errors.New("Firebase refresh did not return a valid, unexpired official credential")
		}
	}

	connection := options.GRPCConn
	if connection == nil {
		client, err := grpc.NewClient(officialAPIHost+":443",
			grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{ServerName: officialAPIHost, MinVersion: tls.VersionTLS12})),
			grpc.WithDisableRetry(),
			grpc.WithDisableServiceConfig(),
			grpc.WithDefaultCallOptions(grpc.ForceCodec(&officialClientCodec{}), grpc.MaxCallRecvMsgSize(officialResponseLimit)),
		)
		if err != nil {
			return nil, errors.New("cannot initialize official gRPC connection")
		}
		defer client.Close()
		connection = client
	}
	base := metadata.Pairs("x-app-version", options.AppVersion, "x-master-version", options.MasterVersion, "x-platform", options.Platform)
	invoke := func(method string, request, response any) error {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		callCtx = metadata.NewOutgoingContext(callCtx, base.Copy())
		var headers, trailers metadata.MD
		err := connection.Invoke(callCtx, method, request, response, grpc.Header(&headers), grpc.Trailer(&trailers))
		if len(headers.Get("x-error-action")) != 0 || len(trailers.Get("x-error-action")) != 0 {
			return fmt.Errorf("official %s requested a client action; export stopped without retry", method)
		}
		if err != nil {
			// Server messages and transport errors may contain credentials. Keep
			// only the code and known method name, never the remote error text.
			return fmt.Errorf("official %s failed (gRPC %s); export stopped without retry", method, status.Code(err))
		}
		return nil
	}
	login := &papi.AuthLoginResponse{}
	if err := invoke(papi.Auth_Login_FullMethodName, &papi.AuthLoginRequest{FirebaseIDToken: credential.IDToken}, login); err != nil {
		return nil, err
	}
	identity := login.GetUserPublic()
	if login.GetRequiredFirebaseReauthenticate() || login.GetGameAuthToken() == "" {
		return nil, errors.New("official login requires fresh credentials from the game client; export stopped")
	}
	if identity == nil || !regexp.MustCompile(`^[A-Z0-9]{8}$`).MatchString(identity.GetPublicUserId()) {
		return nil, errors.New("official login returned invalid user identity")
	}
	if _, err := uuid.Parse(identity.GetServerUserId()); err != nil {
		return nil, errors.New("official login returned invalid server user ID")
	}
	if claims.PublicID != "" && claims.PublicID != identity.GetPublicUserId() {
		return nil, errors.New("official login user identity does not match the supplied credential")
	}
	base.Set("x-auth-token", login.GetGameAuthToken())
	home := &papi.HomeEnterResponse{}
	if err := invoke(papi.Home_Enter_FullMethodName, &papi.HomeEnterRequest{}, home); err != nil {
		return nil, err
	}
	user := &papi.UserGetResponse{}
	if err := invoke(papi.User_Get_FullMethodName, &papi.Empty{}, user); err != nil {
		return nil, err
	}
	if user.GetUser() == nil {
		return nil, errors.New("official User/Get returned an incomplete snapshot")
	}
	if public := user.GetUserPublic(); public != nil &&
		(public.GetPublicUserId() != identity.GetPublicUserId() || public.GetServerUserId() != identity.GetServerUserId()) {
		return nil, errors.New("official User/Get identity differs from the authenticated user")
	}
	return &OfficialSnapshot{AppVersion: options.AppVersion, MasterVersion: options.MasterVersion, Platform: options.Platform,
		CapturedAt: time.Now().UTC(), UserPublic: identity, UserGet: user, HomeEnter: home}, nil
}

// The ordinary game codec can panic on malformed envelopes and expands internal
// gzip payloads without a limit. Keep imported remote responses bounded without
// changing the codec used by gameplay services.
type officialClientCodec struct{ codec.QuaClientCodec }

func (*officialClientCodec) Unmarshal(data []byte, value any) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("invalid official response envelope")
		}
	}()
	message, ok := value.(proto.Message)
	if !ok {
		return errors.New("official response must be protobuf")
	}
	if len(data) == 0 {
		return proto.Unmarshal(nil, message)
	}
	if len(data) < 4 || len(data) > officialResponseLimit || data[2] > 1 || int(data[3])+4 >= len(data) {
		return errors.New("invalid official response envelope")
	}
	compressed := data[2] == 1
	if compressed {
		// This flag is outside the encrypted payload; suppress the shared
		// decoder's unbounded inflate and perform it below with a byte limit.
		data = bytes.Clone(data)
		data[2] = 0
	}
	plain, err := codec.Deserialize(data)
	if err != nil {
		return errors.New("cannot decrypt official response")
	}
	if compressed {
		reader, err := gzip.NewReader(bytes.NewReader(plain))
		if err != nil {
			return errors.New("invalid compressed official response")
		}
		defer reader.Close()
		plain, err = io.ReadAll(io.LimitReader(reader, officialResponseLimit+1))
		if err != nil || len(plain) > officialResponseLimit {
			return errors.New("official response exceeds decompression limit or is malformed")
		}
	}
	if proto.Unmarshal(plain, message) != nil {
		return errors.New("invalid official protobuf response")
	}
	return nil
}

func readOfficialCredential(filename string) (*officialCredential, *officialClaims, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, nil, errors.New("cannot open official credential file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > officialCredentialLimit {
		return nil, nil, errors.New("official credential must be a regular JSON file no larger than 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(file, officialCredentialLimit+1))
	if err != nil || len(data) > officialCredentialLimit {
		return nil, nil, errors.New("cannot read official credential file within size limit")
	}
	credential := &officialCredential{}
	if json.Unmarshal(data, credential) != nil {
		return nil, nil, errors.New("official credential file contains invalid JSON")
	}
	if credential.IDToken == "" {
		credential.IDToken = credential.AccessToken
	}
	claims, err := inspectOfficialToken(credential.IDToken, credential.UserID)
	if err != nil {
		return nil, nil, err
	}
	credential.UserID = claims.UserID
	return credential, claims, nil
}

// Only inspect claims to reject wrong-project credentials and decide whether a
// refresh is needed. Authentication/signature verification belongs to the
// official server; this does not treat unverified claims as authenticated data.
func inspectOfficialToken(token, expectedUserID string) (*officialClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("credential requires a Firebase ID token (id_token or access_token)")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("credential contains a malformed Firebase ID token")
	}
	var header struct {
		Algorithm string `json:"alg"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Algorithm != "RS256" {
		return nil, errors.New("credential does not contain an RS256 Firebase ID token")
	}
	claimBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	claims := &officialClaims{}
	if err != nil || json.Unmarshal(claimBytes, claims) != nil {
		return nil, errors.New("credential contains malformed Firebase token claims")
	}
	if claims.Audience == "solis-firebase" || claims.Issuer == "https://securetoken.google.com/solis-firebase" {
		return nil, errors.New("credential was issued by Solis, not the official server; provide an official Firebase credential")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`).MatchString(claims.Audience) || claims.Issuer != "https://securetoken.google.com/"+claims.Audience {
		return nil, errors.New("credential has inconsistent Firebase issuer and audience")
	}
	if claims.UserID == "" || claims.Subject != claims.UserID || claims.ExpiresAt <= 0 || expectedUserID != "" && expectedUserID != claims.UserID {
		return nil, errors.New("credential has missing or inconsistent Firebase identity claims")
	}
	return claims, nil
}

func refreshOfficialCredential(ctx context.Context, options OfficialExportOptions, old *officialCredential) (*officialCredential, error) {
	if old.RefreshToken == "" || options.FirebaseAPIKey == "" {
		return nil, errors.New("Firebase ID token expired; provide a refresh_token and the official Firebase API key")
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	endpoint := "https://securetoken.googleapis.com/v1/token?" + url.Values{"key": {options.FirebaseAPIKey}}.Encode()
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old.RefreshToken}}
	request, err := http.NewRequestWithContext(refreshCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errors.New("cannot construct Firebase credential refresh")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Android-Package", "game.qualiarts.idolypride")
	transport := options.HTTPTransport
	if transport == nil {
		transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	}
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("Firebase credential refresh failed; no automatic retry")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Firebase credential refresh returned HTTP %d; no automatic retry", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, officialCredentialLimit+1))
	if err != nil || len(data) > officialCredentialLimit {
		return nil, errors.New("invalid Firebase refresh response size")
	}
	credential := &officialCredential{}
	if json.Unmarshal(data, credential) != nil || credential.IDToken == "" || credential.UserID != old.UserID ||
		(old.ProjectID != "" && credential.ProjectID != old.ProjectID) {
		return nil, errors.New("Firebase refresh returned an invalid or inconsistent credential")
	}
	return credential, nil
}
