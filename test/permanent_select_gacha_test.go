package test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestPermanentSelectGachaScenario(t *testing.T) {
	setupTestUser(t)
	const id = smodel.PermanentSelectGachaID
	ctx := t.Context()
	rotation, err := opsolis.FindGachaCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	master, err := opmaster.FindGacha(ctx, id)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatal(err)
	}
	client := papi.NewGachaClient(testConfig.GrpcConn)
	home := profileCall(t, papi.NewHomeClient(testConfig.GrpcConn).Enter, &papi.HomeEnterRequest{})
	if master == nil || !slices.Contains(rotation.GachaIds, id) {
		list := profileCall(t, client.List, &papi.Empty{})
		if slices.Contains(testGachaInfoIDs(home.GachaInfos), id) || slices.Contains(testGachaInfoIDs(list.Gachas), id) {
			t.Fatal("removed select banner is still visible")
		}
		return
	}
	cards, err := opmaster.FindAllCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var eligible []string
	for _, card := range cards {
		if card.InitialRarity == 5 {
			eligible = append(eligible, card.Id)
		}
	}
	slices.Sort(eligible)
	if master.Name != "セレクトガチャ" || master.SelectPickupAmount != 5 || !slices.Equal(master.SelectCardIds, eligible) ||
		master.ViewConditionId != "" || master.UnlockConditionId != "" || master.IsPeriodDisplay {
		t.Fatal("permanent select banner has an incorrect pool or availability")
	}
	if len(eligible) < 6 {
		t.Fatal("reselection scenario needs six eligible cards")
	}
	if len(master.ButtonIds) != 2 {
		t.Fatalf("unexpected buttons: %v", master.ButtonIds)
	}
	rows := map[string]map[string]proto.Message{"Gacha": {id: master}, "GachaButton": {}}
	for _, buttonID := range master.ButtonIds {
		button, err := opmaster.FindGachaButton(ctx, buttonID)
		if err != nil || button.GetGachaId() != id {
			t.Fatalf("button %s: %v", buttonID, err)
		}
		rows["GachaButton"][buttonID] = button
	}
	tag := profileCall(t, papi.NewMasterClient(testConfig.GrpcConn).Get, &papi.Empty{}).GetMasterTag()
	for _, pack := range tag.GetMasterTagPacks() {
		if expected, ok := rows[pack.Type]; ok {
			checkSelectGachaDownload(t, pack, expected)
			delete(rows, pack.Type)
		}
	}
	if len(rows) != 0 {
		t.Fatal("client manifest is missing a select gacha pack")
	}

	if !slices.Contains(testGachaInfoIDs(home.GachaInfos), id) {
		t.Fatal("new account cannot see the select gacha on Home")
	}
	grpcCtx, cancel, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for _, bad := range [][]string{eligible[:4], {eligible[0], eligible[0], eligible[1], eligible[2], eligible[3]}, {eligible[0], eligible[1], eligible[2], eligible[3], "missing-card"}} {
		if _, err := client.SelectCard(grpcCtx, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: bad}); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid pickup list accepted: %v", err)
		}
	}
	if err := opuser.UpsertUserBalance(ctx, testConfig.TestUserSuid, &ptransaction.UserBalance{FreeBalance: 3000}); err != nil {
		t.Fatal(err)
	}
	for i, selection := range [][]string{eligible[:5], eligible[1:6]} {
		profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: selection})
		list := profileCall(t, client.List, &papi.Empty{})
		index := slices.IndexFunc(list.Gachas, func(info *papi.GachaInfo) bool { return info.Id == id })
		if index < 0 || !list.Gachas[index].Unlocked || !slices.Equal(list.Gachas[index].SelectedCardIds, selection) {
			t.Fatal("gacha list lost the user's current pickups")
		}
		chances := profileCall(t, client.Probability, &papi.GachaProbabilityRequest{GachaId: id})
		var pickups []string
		for _, entry := range chances.ProbabilityInfos {
			if entry.IsRatioUp && entry.Probability > 0 {
				pickups = append(pickups, entry.ResourceId)
			}
		}
		slices.Sort(pickups)
		if !slices.Equal(pickups, selection) {
			t.Fatal("advertised pickups differ from selection")
		}
		draw := profileCall(t, client.Draw, &papi.GachaDrawRequest{GachaButtonId: master.ButtonIds[i], ExecCount: 1})
		if len(draw.Rewards) != []int{1, 10}[i] {
			t.Fatalf("unexpected number of rewards: %d", len(draw.Rewards))
		}
	}
	balance, err := opuser.FindUserBalance(ctx, testConfig.TestUserSuid)
	if err != nil || balance.GetFreeBalance() != 0 {
		t.Fatalf("single and ten draws did not consume 3000 diamonds: %v", err)
	}
}

func checkSelectGachaDownload(t *testing.T, pack *ptransaction.MasterTagPack, expected map[string]proto.Message) {
	t.Helper()
	path, err := url.Parse(pack.DownloadUrl)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(testConfig.HttpUrl + path.EscapedPath())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), pack.FileName))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(hash, file), io.LimitReader(response.Body, int64(pack.FileSize)+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil || response.StatusCode != http.StatusOK || size != int64(pack.FileSize) || hex.EncodeToString(hash.Sum(nil)) != pack.FileName {
		t.Fatalf("download did not match %s manifest", pack.Type)
	}
	err = crypto.IterateMasterDb(t.Context(), file.Name(), pack.CryptoKey, pack.Type, func(row map[string]any) error {
		id, _ := row["Id"].(string)
		if want := expected[id]; want != nil {
			got := want.ProtoReflect().New().Interface()
			if err := proto.Unmarshal(row["data"].([]byte), got); err != nil {
				return err
			}
			if !proto.Equal(got, want) {
				t.Fatalf("client/master record mismatch for %s", id)
			}
			delete(expected, id)
		}
		return nil
	})
	if err != nil || len(expected) != 0 {
		t.Fatalf("missing or unreadable client %s entries: %v", pack.Type, err)
	}
}
