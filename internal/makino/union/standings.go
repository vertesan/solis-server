package union

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
)

type Board struct {
	IDs     []string
	Matches []Match
	Scores  map[Match]*smodel.GvgMatch
	Results map[string]*papi.GuildGvgSeasonResult
}

func MatchKey(number int64, division string, m Match) string {
	return fmt.Sprintf("%d:%s:%d:%s", number, division, m.Round, m.A)
}

// Spread simultaneous personal bests over a bounded set of accumulator
// documents; group reads sum at most 16 partial scores for a daily pairing.
const scoreBuckets = 16

func MatchKeys(key string) []string {
	keys := make([]string, 1, 1+scoreBuckets)
	keys[0] = key
	for i := range scoreBuckets {
		keys = append(keys, key+":"+strconv.Itoa(i))
	}
	return keys
}
func ScoreKey(key, suid string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(suid))
	return key + ":" + strconv.Itoa(int(h.Sum32()%scoreBuckets))
}
func higherMVP(candidate *papi.GuildGvgMatchRankInfo, candidateID string, current *papi.GuildGvgMatchRankInfo, currentID string) bool {
	return candidate != nil && (current == nil || candidate.Point > current.Point || candidate.Point == current.Point && candidateID < currentID)
}

func Standings(ctx context.Context, s Season, division string) (*Board, error) {
	ids, matches, err := Fixtures(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(matches)*(1+scoreBuckets))
	for _, m := range matches {
		keys = append(keys, MatchKeys(MatchKey(s.Number, division, m))...)
	}
	docs, err := opsolis.FindGvgMatches(ctx, keys)
	if err != nil {
		return nil, err
	}
	b := &Board{IDs: ids, Matches: matches, Scores: map[Match]*smodel.GvgMatch{}, Results: map[string]*papi.GuildGvgSeasonResult{}}
	for _, id := range ids {
		b.Results[id] = new(papi.GuildGvgSeasonResult)
	}
	for _, m := range matches {
		key := MatchKey(s.Number, division, m)
		doc := &smodel.GvgMatch{ID: key}
		for _, k := range MatchKeys(key) {
			part := docs[k]
			if part == nil {
				continue
			}
			if k == key {
				doc.WeightA, doc.WeightB = part.WeightA, part.WeightB
			}
			if part.ScoreA < 0 || part.ScoreB < 0 || doc.ScoreA > math.MaxInt64-part.ScoreA || doc.ScoreB > math.MaxInt64-part.ScoreB {
				return nil, fmt.Errorf("invalid union score bucket %s", k)
			}
			doc.ScoreA += part.ScoreA
			doc.ScoreB += part.ScoreB
			if higherMVP(part.MVPA, part.MvpSuidA, doc.MVPA, doc.MvpSuidA) {
				doc.MVPA, doc.MvpSuidA = part.MVPA, part.MvpSuidA
			}
			if higherMVP(part.MVPB, part.MvpSuidB, doc.MVPB, doc.MvpSuidB) {
				doc.MVPB, doc.MvpSuidB = part.MVPB, part.MvpSuidB
			}
		}
		b.Scores[m] = doc
		a, z := b.Results[m.A], b.Results[m.B]
		if doc.ScoreA < 0 || doc.ScoreB < 0 || a.SeasonTotalPoint > math.MaxInt64-doc.ScoreA || z.SeasonTotalPoint > math.MaxInt64-doc.ScoreB {
			return nil, fmt.Errorf("invalid union scores for match %s", doc.ID)
		}
		a.SeasonTotalPoint += doc.ScoreA
		z.SeasonTotalPoint += doc.ScoreB
		if m.Round >= s.Match || len(docs) == 0 {
			continue
		}
		switch {
		case doc.ScoreA > doc.ScoreB:
			a.SeasonWinCount++
			z.SeasonLoseCount++
		case doc.ScoreB > doc.ScoreA:
			z.SeasonWinCount++
			a.SeasonLoseCount++
		default:
			a.SeasonDrawCount++
			z.SeasonDrawCount++
		}
	}
	if len(docs) == 0 && !s.Active() {
		return b, nil
	}
	order := slices.Clone(ids)
	slices.SortFunc(order, func(a, c string) int {
		left, right := b.Results[a], b.Results[c]
		return cmp.Or(cmp.Compare(right.SeasonWinCount, left.SeasonWinCount), cmp.Compare(right.SeasonTotalPoint, left.SeasonTotalPoint), cmp.Compare(a, c))
	})
	for i, id := range order {
		b.Results[id].SeasonRank = int32(i + 1)
	}
	return b, nil
}
func (b *Board) Info(s Season, m Match, guild string) *papi.GvgSeasonMatchInfo {
	d := b.Scores[m]
	a, z, aw, zw := d.ScoreA, d.ScoreB, d.WeightA, d.WeightB
	if m.B == guild {
		a, z = z, a
		aw, zw = zw, aw
	}
	v := &papi.GvgSeasonMatchInfo{MatchNumber: m.Round, OpponentGuildId: m.Opponent(guild), Point: a, OpponentPoint: z, MemberAmountWeightPermil: int32(aw), OpponentMemberAmountWeightPermil: int32(zw)}
	if m.Round < s.Match {
		switch {
		case a > z:
			v.ResultType = penum.GvgMatchResultType_GvgMatchResultType_Win
		case z > a:
			v.ResultType = penum.GvgMatchResultType_GvgMatchResultType_Lose
		default:
			v.ResultType = penum.GvgMatchResultType_GvgMatchResultType_Draw
		}
	}
	return v
}
