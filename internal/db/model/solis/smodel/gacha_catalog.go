package smodel

import "fmt"

const (
	// PermanentSelectGachaID identifies the original all-idol banner on existing installations.
	PermanentSelectGachaID        = "solis-gacha-select"
	PermanentSelectSunnyTrinityID = "solis-gacha-select-sunny-trinity"
	PermanentSelectTsukiLizNoirID = "solis-gacha-select-tsuki-liznoir"
	PermanentSelectOthersID       = "solis-gacha-select-others"
	PermanentSelectPointID        = "solis-item-gacha-point-select"
)

func PermanentSelectGachaIDs() []string {
	return []string{PermanentSelectSunnyTrinityID, PermanentSelectTsukiLizNoirID, PermanentSelectOthersID}
}

func PermanentSelectGachaForGroup(characterGroupID string) string {
	switch characterGroupID {
	case "character_group_2", "character_group_3": // サニーピース, TRINITYAiLE
		return PermanentSelectSunnyTrinityID
	case "character_group_1", "character_group_4": // 月のテンペスト, LizNoir
		return PermanentSelectTsukiLizNoirID
	default:
		return PermanentSelectOthersID
	}
}

func PermanentSelectButtonID(gachaID string, drawCount int32) string {
	return fmt.Sprintf("btn-%02d-%s", drawCount, gachaID)
}

func IsPermanentSelectGacha(id string) bool {
	switch id {
	case PermanentSelectGachaID, PermanentSelectSunnyTrinityID, PermanentSelectTsukiLizNoirID, PermanentSelectOthersID:
		return true
	}
	return false
}

func PermanentSelectExchangeID(cardID string) string {
	return "solis-exchange-select-" + cardID
}

// GachaCatalog selects the ongoing rotation without altering official master
// data. Explicit rosters may reopen past events while retaining prerequisites.
type GachaCatalog struct {
	UseMasterCatalog    bool     `yaml:"useMasterCatalog" json:"useMasterCatalog" bson:"useMasterCatalog"`
	GachaIds            []string `yaml:"gachaIds" json:"gachaIds" bson:"gachaIds"`
	IgnoreOfficialDates bool     `yaml:"ignoreOfficialDates" json:"ignoreOfficialDates" bson:"ignoreOfficialDates"`
}

func (catalog *GachaCatalog) Validate() error {
	if catalog == nil {
		return fmt.Errorf("gacha catalog is required")
	}
	seen := make(map[string]struct{}, len(catalog.GachaIds))
	for _, id := range catalog.GachaIds {
		if id == "" {
			return fmt.Errorf("gacha IDs cannot be empty")
		}
		if _, exists := seen[id]; exists {
			return fmt.Errorf("gacha catalog repeats %q", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}
