package test

import (
	"context"
	"math"
	"testing"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
)

func TestHomeRouletteHiddenScenario(t *testing.T) {
	setupTestUser(t)
	lock, err := opmaster.FindFunctionLock(t.Context(), penum.FunctionLockType_FunctionLockType_Roulette)
	if err != nil {
		t.Fatal(err)
	}
	if lock.RequiredManagerLevel != math.MaxInt32 {
		t.Fatalf("client can show Roulette at manager level %d", lock.RequiredManagerLevel)
	}
	// A custom or restored menu catalog can include a second path to Roulette.
	bannerID := "test-roulette-" + uuid.NewString()
	if err := opsolis.UpsertMenuBanner(t.Context(), &papi.Banner{Id: bannerID, LinkType: penum.LinkType_LinkType_Roulette}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := opsolis.DeleteMenuBanner(context.Background(), bannerID); err != nil {
			t.Error(err)
		}
	})
	area, err := opmaster.FindArea(t.Context(), "area-main-004")
	if err != nil {
		t.Fatal(err)
	}
	questSeedFullArea(t, area)
	setCardTrainingItem(t, "item-roulette-dev", 1)
	home := profileCall(t, papi.NewHomeClient(testConfig.GrpcConn).Enter, &papi.HomeEnterRequest{})
	if home.RouletteInfo != nil {
		t.Fatal("Home/Enter advertised a Roulette draw")
	}
	for _, banner := range home.GetBannerInfo().GetMenuBanners() {
		if banner.LinkType == penum.LinkType_LinkType_Roulette {
			t.Fatal("Home/Enter advertised a Roulette menu banner")
		}
	}
}
