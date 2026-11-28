// Package union defines the local VENUS Union season calendar and fixtures.
package union

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	Day   = int64(24 * time.Hour / time.Millisecond)
	Cycle = 14 * Day
	// Official season 63 began at 00:00 JST September 15, 2026. Local seasons
	// repeat its seven daily rounds, with a week between seasons for transfers.
	anchor = int64(1789398000000)
)

type Season struct {
	Number int64
	Start  int64
	Match  int32
}

func At(ms int64) Season {
	elapsed := ms - anchor
	cycle := elapsed / Cycle
	if elapsed%Cycle < 0 {
		cycle--
	}
	start := anchor + cycle*Cycle
	return Season{63 + cycle, start, int32((ms-start)/Day) + 1}
}
func FromNumber(number int64) Season { return Season{number, anchor + (number-63)*Cycle, 8} }
func (s Season) Active() bool        { return s.Match >= 1 && s.Match <= 7 }
func (s Season) AggregateEnd() int64 { return s.Start + 7*Day + int64(time.Hour/time.Millisecond) }
func (s Season) ID() string          { return fmt.Sprintf("gvg-season-%03d", s.Number) }
func (s Season) Info() *papi.GvgSeasonInfo {
	return &papi.GvgSeasonInfo{Id: s.ID(), Name: strconv.FormatInt(s.Number, 10), StartTime: s.Start, AggregateEndTime: s.AggregateEnd(), ChallengeRewardId: "rd_auto;guild_medal;;200", ChallengeItemId: "item-quest_contest_ticket", WinRewardId: "rd_auto;stone;;50"}
}

// A match is keyed by the ordered fixture; each unordered pair plays exactly once.
type Match struct {
	Round int32
	A, B  string
}

func (m Match) Opponent(guild string) string {
	if m.A == guild {
		return m.B
	}
	if m.B == guild {
		return m.A
	}
	return ""
}
func Fixtures(ctx context.Context) ([]string, []Match, error) {
	masters, err := opmaster.FindAllGuilds(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(masters) != 8 {
		return nil, nil, fmt.Errorf("union round robin requires eight guilds, got %d", len(masters))
	}
	ids := make([]string, 0, 8)
	for _, g := range masters {
		ids = append(ids, g.Id)
	}
	rotation := slices.Clone(ids)
	var matches []Match
	for r := int32(1); r <= 7; r++ {
		for i := 0; i < 4; i++ {
			matches = append(matches, Match{r, rotation[i], rotation[7-i]})
		}
		last := rotation[7]
		copy(rotation[2:], rotation[1:7])
		rotation[1] = last
	}
	return ids, matches, nil
}
func MatchFor(matches []Match, guild string, round int32) (Match, bool) {
	for _, m := range matches {
		if m.Round == round && m.Opponent(guild) != "" {
			return m, true
		}
	}
	return Match{}, false
}

//go:embed season.json
var catalogBytes []byte
var catalog = func() *papi.GvgTopInfo {
	v := new(papi.GvgTopInfo)
	if err := protojson.Unmarshal(catalogBytes, v); err != nil {
		panic(err)
	}
	return v
}()

func Catalog() *papi.GvgTopInfo { return proto.Clone(catalog).(*papi.GvgTopInfo) }
