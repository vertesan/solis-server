package umodel

import (
	"time"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
)

type BattleMember struct {
	EndsAt         int64     `bson:"endsAt"`
	ID             string    `bson:"_id"`
	SUID           string    `bson:"SUID"`
	Season         string    `bson:"season"`
	Division       string    `bson:"division"`
	PublicID       string    `bson:"publicId"`
	Name           string    `bson:"name"`
	Emblem         string    `bson:"emblem"`
	ManagerLevel   int32     `bson:"managerLevel"`
	Point          int64     `bson:"point"`
	ExpiresAt      time.Time `bson:"expiresAt"`
	RewardReceived bool      `bson:"rewardReceived,omitempty"`
}
type PvpSeason struct {
	Positions     []*ptransaction.UserDeckPosition `bson:"positions,omitempty"`
	BattleMember  `bson:",inline"`
	Day           int64 `bson:"day"`
	Used, Tickets int32
	DeckNumber    int32                      `bson:"deckNumber"`
	DeckName      string                     `bson:"deckName"`
	Cards         []*papi.LiveBattleCardInfo `bson:"cards"`
}

type LeagueSeason struct {
	FinalResult      *papi.LeagueSeasonResultInfo `bson:"finalResult,omitempty"`
	LatestResultDate int64                        `bson:"latestResultDate,omitempty"`
	NewsReadDate     int64                        `bson:"newsReadDate,omitempty"`
	Joined           bool                         `bson:"joined"`
	Grade            int32                        `bson:"grade"`
	HighestGrade     int32                        `bson:"highestGrade"`
	BattleMember     `bson:",inline"`
	DeckA            []*papi.LiveCardInfo `bson:"deckA"`
	DeckB            []*papi.LiveCardInfo `bson:"deckB"`
	Wins, Losses     int32
}
type LeagueDay struct {
	InvalidLineup      bool   `bson:"invalidLineup,omitempty"`
	UnavailableMatches int32  `bson:"unavailableMatches,omitempty"`
	ID                 string `bson:"_id"`
	SUID               string `bson:"SUID"`
	Season             string `bson:"season"`
	Division           string `bson:"division"`
	Date               int64  `bson:"date"`
	Point              int64  `bson:"point"` // rating at check-in, used to match nearby opponents
	PublicID           string `bson:"publicId"`
	Name               string `bson:"name"`
	Ready              bool   `bson:"ready"`
	Settled            bool   `bson:"settled"`
	DeckA, DeckB       []*ptransaction.UserDeckPosition
	CardsA, CardsB     []*papi.LiveCardInfo
	Result             *papi.LeagueDailyResultInfo
	Battles            []*papi.LeagueBattleResultInfo
	// Preserve the original account identity even if someone reuses a public ID.
	OpponentSUIDs []string  `bson:"opponentSUIDs"`
	ExpiresAt     time.Time `bson:"expiresAt"`
}
type LeagueCardStat struct {
	ID                         string `bson:"_id"`
	SUID                       string `bson:"SUID"`
	Season                     string `bson:"season"`
	Division                   string `bson:"division"`
	PublicID                   string `bson:"publicId"`
	Name                       string
	Emblem                     string
	CardID                     string `bson:"cardId"`
	Card                       *papi.LeagueCardInfo
	Highest                    int64 `bson:"highest"`
	Rate                       int32 `bson:"rate"`
	MVP                        int32 `bson:"mvp"`
	Joins, Successes, Attempts int32
	ExpiresAt                  time.Time `bson:"expiresAt"`
}
