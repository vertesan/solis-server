package guild

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *GuildServer) List(ctx context.Context, _ *papi.Empty) (*papi.GuildListResponse, error) {
	suid := viber.GetSuid(ctx).String()
	now := time.Now().UnixMilli()
	season := union.At(now)
	number := season.Number - 1
	if now >= season.AggregateEnd() {
		number++
	}
	var guilds []*papi.GuildParam
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		board, err := union.Standings(ctx, union.FromNumber(number), user.DivisionId)
		if err != nil {
			return nil, err
		}
		counts := map[string]int64{}
		for _, id := range board.IDs {
			n, err := opuser.GuildMemberCount(ctx, user.DivisionId, id)
			if err != nil {
				return nil, err
			}
			counts[id] = n
		}
		weak := slices.Clone(board.IDs)
		slices.SortFunc(weak, func(a, b string) int {
			return cmp.Or(cmp.Compare(counts[a], counts[b]), cmp.Compare(board.Results[a].SeasonWinCount, board.Results[b].SeasonWinCount), cmp.Compare(board.Results[a].SeasonTotalPoint, board.Results[b].SeasonTotalPoint), cmp.Compare(a, b))
		})
		guilds = make([]*papi.GuildParam, 0, len(board.IDs))
		for _, id := range board.IDs {
			rank := int32(1)
			for _, n := range counts {
				if n > counts[id] {
					rank++
				}
			}
			guilds = append(guilds, &papi.GuildParam{Id: id, WeaknessRank: int32(slices.Index(weak, id) + 1), MemberAmountRank: rank, PrevSeasonResult: board.Results[id]})
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.GuildListResponse{Guilds: guilds, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
