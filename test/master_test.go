package test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	// "github.com/vertesan/solis-server/internal/db"
	// "github.com/vertesan/solis-server/internal/db/store/opsolis"
	pb "github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestMasterServiceScenario(t *testing.T) {
	setupTestUser(t)
	client := pb.NewMasterClient(testConfig.GrpcConn)
	basic, cancelBasic := getBasicGrpcCtx()
	defer cancelBasic()
	if _, err := client.GetVersion(basic, &pb.MasterGetVersionRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("GetVersion without authentication returned %v", err)
	}
	ctx, cancel, err := getTokenedGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()

	manifest, err := client.Get(ctx, &pb.Empty{})
	if err != nil {
		t.Fatal(err)
	}
	tag := manifest.GetMasterTag()
	for _, knownVersion := range []string{"", "outdated"} {
		versionCtx := ctx
		if knownVersion != "" {
			versionCtx = metadata.AppendToOutgoingContext(ctx, "x-master-version", knownVersion)
		}
		version, err := client.GetVersion(versionCtx, &pb.MasterGetVersionRequest{})
		if err != nil || version.GetVersion() == "" || version.GetVersion() != tag.GetVersion() {
			t.Fatalf("GetVersion with client version %q returned %q, want %q: %v", knownVersion, version.GetVersion(), tag.GetVersion(), err)
		}
	}
	ctx = metadata.AppendToOutgoingContext(ctx, "x-master-version", tag.GetVersion())
	rule, err := client.Rule(ctx, &pb.MasterRuleRequest{RuleType: penum.RuleType_RuleType_Usage})
	if err != nil || rule.GetText() != "" {
		t.Fatalf("Rule returned %q: %v", rule.GetText(), err)
	}
	inquiry, err := client.GetInquiryTemplate(ctx, &pb.MasterGetInquiryTemplateRequest{TemplateType: penum.InquiryTemplateType_InquiryTemplateType_AccountRecovery})
	if err != nil || inquiry.GetText() != "" {
		t.Fatalf("GetInquiryTemplate returned %q: %v", inquiry.GetText(), err)
	}

	// Compare every category, including nested content, with the published client pack.
	var expected map[string]*pmaster.HelpCategory
	for _, pack := range tag.GetMasterTagPacks() {
		if pack.Type != "HelpCategory" {
			continue
		}
		rows, err := crypto.DecryptMasterDbFile(pack.Type, filepath.Join(config.GetDBDir(), pack.FileName), pack.CryptoKey)
		if err != nil {
			t.Fatal(err)
		}
		expected = make(map[string]*pmaster.HelpCategory, len(rows))
		for _, row := range rows {
			category := new(pmaster.HelpCategory)
			if err := proto.Unmarshal(row["data"].([]byte), category); err != nil {
				t.Fatal(err)
			}
			expected[category.Id] = category
		}
		break
	}
	if expected == nil {
		t.Fatal("manifest is missing the HelpCategory pack")
	}
	for _, helpType := range penum.HelpType_value {
		resp, err := client.GetHelpCategory(ctx, &pb.MasterGetHelpCategoryRequest{HelpType: penum.HelpType(helpType)})
		if err != nil {
			t.Fatal(err)
		}
		var previous *pmaster.HelpCategory
		for _, category := range resp.HelpCategories {
			if int32(category.Type) != helpType || !proto.Equal(category, expected[category.Id]) {
				t.Fatalf("unexpected category %q for help type %d", category.Id, helpType)
			}
			if previous != nil && (previous.Order > category.Order || (previous.Order == category.Order && previous.Id >= category.Id)) {
				t.Fatalf("category %q is out of order after %q", category.Id, previous.Id)
			}
			delete(expected, category.Id)
			previous = category
		}
	}
	if len(expected) != 0 {
		t.Fatalf("GetHelpCategory omitted %d published categories", len(expected))
	}
}

func TestDownloadRawMasterDatabase(t *testing.T) {
	setupTestUser(t)

	// if err := db.Connect(); err != nil {
	// 	t.Fatalf("failed connecting db: %v", err)
	// }
	// serverProfile, err := opsolis.GetServerProfile(context.Background())
	// if err != nil {
	// 	t.Fatalf("failed getting serverProfile: %v", err)
	// }
	// new client
	client := pb.NewMasterClient(testConfig.GrpcConn)
	// prepare context
	ctx, cancel, err := getTokenedGrpcCtx()
	if err != nil {
		t.Fatalf("%v", err)
	}
	defer cancel()
	// invoke RPC
	resp1, err := client.Get(ctx, &pb.Empty{})
	if err != nil {
		t.Fatalf("could not send request: %v", err)
	}
	// if resp1.MasterTag.Version != serverProfile.MasterVersion {
	// 	t.Error("master db version mismatches")
	// }
	if len(resp1.MasterTag.MasterTagPacks) < 1 {
		t.Error("masterTagPacks has 0 length")
	}
	t.Logf("%v", resp1)

	url := resp1.MasterTag.MasterTagPacks[0].DownloadUrl
	t.Logf("original url: %s", url)
	url = strings.Replace(url, "https://climaster.game-idolypride.jp", testConfig.HttpUrl, 1)
	t.Logf("replaced url: %s", url)
	resp2, err := testConfig.HttpClient.Get(fmt.Sprintf("%s", url))
	if err != nil {
		t.Fatalf("failed downloading db file: %v", err)
	}
	if resp2.StatusCode() != 200 {
		t.Fatalf("failed downloading db file, status code: %d", resp2.StatusCode())
	}
	bodyLen := len(resp2.Body())
	if bodyLen == 0 {
		t.Fatalf("empty db file, length: %d", bodyLen)
	}
}

// func TestUnmarshalMasterBinary(t *testing.T) {
// 	resp, err := testConfig.HttpClient.Get(fmt.Sprintf("%s/getSetting", testConfig.HttpUrl))
// 	if err != nil {
// 		t.Fatalf("failed to getSetting: %v", err)
// 	}
// 	t.Logf("resp: %v", resp.String())
// }
