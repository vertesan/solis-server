package umodel

import "github.com/vertesan/solis-server/internal/proto/papi"

// UserGvgSeason keeps seven daily personal bests and once-per-match rewards.
type UserGvgSeason struct {
	SUID       string                `bson:"SUID"`
	Season     int64                 `bson:"season"`
	DivisionID string                `bson:"divisionId"`
	GuildID    string                `bson:"guildId"`
	Points     [7]int64              `bson:"points"`
	Attempts   [7]int64              `bson:"attempts"`
	Challenged [7]bool               `bson:"challenged"`
	Won        [7]bool               `bson:"won"`
	TotalPoint int64                 `bson:"totalPoint"`
	DeckNumber int32                 `bson:"deckNumber"`
	Ranked     bool                  `bson:"ranked"`
	Ranking    *papi.LiveRankingInfo `bson:"ranking"`
	Settled    bool                  `bson:"settled"`
}
