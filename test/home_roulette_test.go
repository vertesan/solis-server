package test

import (
	"testing"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
)

func TestHomeRouletteHiddenScenario(t *testing.T) {
	setupTestUser(t)
	lock, err := opmaster.FindFunctionLock(t.Context(), penum.FunctionLockType_FunctionLockType_Roulette)
	if err != nil {
		t.Fatal(err)
	}
	condition, err := opmaster.FindCondition(t.Context(), lock.UnlockConditionId)
	if err != nil {
		t.Fatal(err)
	}
	if len(condition.Settings) != 1 || condition.Settings[0].GetTerm().GetNowBefore() != 1 {
		t.Fatal("downloadable Roulette function lock still has an active unlock path")
	}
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
