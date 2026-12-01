package test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// No real official endpoint is contacted. The entire minimal export flow is
// exercised with local transports, using only the configured test-user IDs.
func TestOfficialUserExportMinimalScenario(t *testing.T) {
	const firebaseUser = "configured-test-user-firebase"
	const refreshSecret = "refresh-secret-never-in-output"
	const gameSecret = "game-secret-never-in-output"
	const apiKey = "test-api-key"
	token := func(project string, expired bool) string {
		exp := time.Now().Add(time.Hour).Unix()
		if expired {
			exp = time.Now().Add(-time.Hour).Unix()
		}
		claims, err := json.Marshal(map[string]any{
			"iss": "https://securetoken.google.com/" + project, "aud": project,
			"user_id": firebaseUser, "sub": firebaseUser, "puid": testConfig.TestUserPublicId, "exp": exp,
		})
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims) + ".c2lnbmF0dXJl"
	}
	identity := &ptransaction.UserPublic{ServerUserId: testConfig.TestUserSuid, PublicUserId: testConfig.TestUserPublicId}
	cases := []struct {
		name, project, failMethod, actionMethod      string
		expired, redirect, wrongUser, reauthenticate bool
		wantCalls, wantRefresh                       int
		wantError                                    string
	}{
		{name: "fresh credential", wantCalls: 3},
		{name: "refresh expired credential once", expired: true, wantRefresh: 1, wantCalls: 3},
		{name: "reject local token before network", project: "solis-firebase", wantError: "issued by Solis"},
		{name: "do not assume Storage bucket is auth project", project: "another-firebase-project", wantCalls: 3},
		{name: "stop on authentication failure", failMethod: papi.Auth_Login_FullMethodName, wantCalls: 1, wantError: "Unauthenticated"},
		{name: "stop on home title action", actionMethod: papi.Home_Enter_FullMethodName, wantCalls: 2, wantError: "client action"},
		{name: "reject identity change", wrongUser: true, wantCalls: 3, wantError: "identity differs"},
		{name: "do not reauthenticate automatically", reauthenticate: true, wantCalls: 1, wantError: "fresh credentials"},
		{name: "do not follow refresh redirect", expired: true, redirect: true, wantRefresh: 1, wantError: "HTTP 302"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := tc.project
			if project == "" {
				project = "udc-idolypride"
			}
			idToken := token(project, tc.expired)
			credential, err := json.Marshal(map[string]string{"id_token": idToken, "access_token": idToken, "refresh_token": refreshSecret, "user_id": firebaseUser, "project_id": "official-project-number"})
			if err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(t.TempDir(), "user.json")
			if err := os.WriteFile(filename, credential, 0600); err != nil {
				t.Fatal(err)
			}
			refreshCount := 0
			expectedToken := idToken
			transport := officialTestTransport(func(request *http.Request) (*http.Response, error) {
				refreshCount++
				if request.Method != http.MethodPost || request.URL.Scheme != "https" || request.URL.Host != "securetoken.googleapis.com" || request.URL.Path != "/v1/token" || request.URL.Query().Get("key") != apiKey {
					t.Fatal("unexpected official HTTP request")
				}
				body, err := io.ReadAll(request.Body)
				if err != nil {
					t.Fatal(err)
				}
				form, err := url.ParseQuery(string(body))
				if err != nil || form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != refreshSecret || request.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
					t.Fatal("invalid credential refresh encoding")
				}
				if tc.redirect {
					return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://example.invalid/steal"}}, Body: io.NopCloser(strings.NewReader("do not follow")), Request: request}, nil
				}
				expectedToken = token("udc-idolypride", false)
				data, _ := json.Marshal(map[string]string{"id_token": expectedToken, "user_id": firebaseUser, "project_id": "official-project-number"})
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(data))), Request: request}, nil
			})
			methods := []string{}
			connection := &officialTestConnection{invoke: func(ctx context.Context, method string, request, response any, options ...grpc.CallOption) error {
				methods = append(methods, method)
				md, _ := metadata.FromOutgoingContext(ctx)
				if md.Get("x-app-version")[0] != "6.1.1" || md.Get("x-platform")[0] != "Android" || md.Get("x-master-version")[0] != "official-version" || len(md.Get("x-app-request-id")) != 0 {
					t.Fatal("incorrect metadata or unexpected mutating-request identifier")
				}
				if method == tc.actionMethod {
					for _, option := range options {
						if header, ok := option.(grpc.HeaderCallOption); ok {
							*header.HeaderAddr = metadata.Pairs("x-error-action", "title")
						}
					}
					return nil
				}
				if method == tc.failMethod {
					return status.Error(codes.Unauthenticated, idToken+refreshSecret+gameSecret)
				}
				switch method {
				case papi.Auth_Login_FullMethodName:
					if request.(*papi.AuthLoginRequest).GetFirebaseIDToken() != expectedToken || len(md.Get("x-auth-token")) != 0 {
						t.Fatal("incorrect authentication credential")
					}
					proto.Merge(response.(*papi.AuthLoginResponse), &papi.AuthLoginResponse{GameAuthToken: gameSecret, UserPublic: identity, RequiredFirebaseReauthenticate: tc.reauthenticate})
				case papi.Home_Enter_FullMethodName:
					if md.Get("x-auth-token")[0] != gameSecret {
						t.Fatal("missing game token")
					}
					proto.Merge(response.(*papi.HomeEnterResponse), &papi.HomeEnterResponse{CurrentMainAreaId: "test-area"})
				case papi.User_Get_FullMethodName:
					if md.Get("x-auth-token")[0] != gameSecret {
						t.Fatal("missing game token")
					}
					public := proto.Clone(identity).(*ptransaction.UserPublic)
					if tc.wrongUser {
						public.PublicUserId = "WRONGUSR"
					}
					proto.Merge(response.(*papi.UserGetResponse), &papi.UserGetResponse{User: &ptransaction.User{Name: "test"}, UserPublic: public})
				default:
					t.Fatalf("unnecessary official RPC: %s", method)
				}
				return nil
			}}
			snapshot, err := usertransfer.ExportOfficial(t.Context(), usertransfer.OfficialExportOptions{
				CredentialFile: filename, AppVersion: "6.1.1", MasterVersion: "official-version", Platform: "Android", FirebaseAPIKey: apiKey,
				GRPCConn: connection, HTTPTransport: transport,
			})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected %q error, got %v", tc.wantError, err)
				}
				for _, secret := range []string{idToken, refreshSecret, gameSecret} {
					if strings.Contains(err.Error(), secret) {
						t.Fatal("official export error leaked credentials")
					}
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if !proto.Equal(snapshot.UserPublic, identity) || snapshot.UserGet.GetUser().GetName() != "test" || snapshot.HomeEnter.GetCurrentMainAreaId() != "test-area" || snapshot.CapturedAt.IsZero() {
					t.Fatal("incomplete exported snapshot")
				}
				data, err := json.Marshal(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				for _, secret := range []string{idToken, refreshSecret, gameSecret} {
					if strings.Contains(string(data), secret) {
						t.Fatal("snapshot contains credential")
					}
				}
			}
			if len(methods) != tc.wantCalls || refreshCount != tc.wantRefresh {
				t.Fatalf("RPC/refresh calls = %d/%d, want %d/%d", len(methods), refreshCount, tc.wantCalls, tc.wantRefresh)
			}
			if tc.wantCalls == 3 && !reflect.DeepEqual(methods, []string{papi.Auth_Login_FullMethodName, papi.Home_Enter_FullMethodName, papi.User_Get_FullMethodName}) {
				t.Fatal("incorrect export RPC ordering")
			}
			unchanged, err := os.ReadFile(filename)
			if err != nil || string(unchanged) != string(credential) {
				t.Fatal("export modified the credential file")
			}
		})
	}
}

type officialTestTransport func(*http.Request) (*http.Response, error)

func (f officialTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type officialTestConnection struct {
	invoke func(context.Context, string, any, any, ...grpc.CallOption) error
}

func (c *officialTestConnection) Invoke(ctx context.Context, method string, request, response any, options ...grpc.CallOption) error {
	return c.invoke(ctx, method, request, response, options...)
}

func (*officialTestConnection) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("official export must not open streams")
}
