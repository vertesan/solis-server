package smodel

import "github.com/vertesan/solis-server/internal/proto/papi"

// GvgMatch holds the two unions' weighted scores and fixed match-day weights.
type GvgMatch struct {
	ID       string                      `bson:"_id"`
	ScoreA   int64                       `bson:"scoreA"`
	ScoreB   int64                       `bson:"scoreB"`
	MVPA     *papi.GuildGvgMatchRankInfo `bson:"mvpA,omitempty"`
	MVPB     *papi.GuildGvgMatchRankInfo `bson:"mvpB,omitempty"`
	MvpSuidA string                      `bson:"mvpSuidA,omitempty"`
	MvpSuidB string                      `bson:"mvpSuidB,omitempty"`
	WeightA  int64                       `bson:"weightA"`
	WeightB  int64                       `bson:"weightB"`
}
