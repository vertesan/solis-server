package gvg

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*GvgServer) Top(ctx context.Context, _ *papi.Empty) (*papi.GvgTopResponse, error) {
	s := union.At(time.Now().UnixMilli())
	suid := viber.GetSuid(ctx).String()
	response := &papi.GvgTopResponse{CommonResponse: viber.NewCommonResponse(nil)}
	if !s.Active() {
		return response, nil
	}
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		u, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		if u.GuildId == "" {
			return nil, nil
		}
		b, err := union.Standings(ctx, s, u.DivisionId)
		if err != nil {
			return nil, err
		}
		g := b.Results[u.GuildId]
		if g == nil {
			return nil, viber.FailedPreconditionf("user union is missing")
		}
		row, err := playerSeason(ctx, suid, s, u)
		if err != nil {
			return nil, err
		}
		info := union.Catalog()
		info.GvgSeason = s.Info()
		personal := &papi.UserGvgSeasonInfo{Points: row.Points[:s.Match], TotalPoint: row.TotalPoint, RankRatePercent: 100, GuildRank: g.SeasonRank, WinCount: g.SeasonWinCount, LoseCount: g.SeasonLoseCount, DrawCount: g.SeasonDrawCount, HasChallenged: row.Challenged[s.Match-1], IsCurrentMatchWin: row.Won[s.Match-1]}
		if row.Ranking != nil {
			personal.Rank, personal.RankRatePercent, err = opuser.GvgRank(ctx, row)
			if err != nil {
				return nil, err
			}
		}
		for _, m := range b.Matches {
			if m.Opponent(u.GuildId) == "" {
				continue
			}
			mi := b.Info(s, m, u.GuildId)
			info.SeasonMatches = append(info.SeasonMatches, mi)
			if m.Round == s.Match {
				opp := b.Results[mi.OpponentGuildId]
				personal.GuildPoint = mi.Point
				info.CurrentMatch = &papi.GvgCurrentSeasonMatchInfo{MatchNumber: s.Match, EndTime: s.Start + int64(s.Match)*union.Day, OpponentGuildId: mi.OpponentGuildId, OpponentRank: opp.SeasonRank, OpponentPoint: mi.OpponentPoint, OpponentWinCount: opp.SeasonWinCount, OpponentLoseCount: opp.SeasonLoseCount, OpponentDrawCount: opp.SeasonDrawCount}
				mi.Point, mi.OpponentPoint = 0, 0
			}
		}
		info.UserGvgSeason = personal
		response.TopResult = info
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
