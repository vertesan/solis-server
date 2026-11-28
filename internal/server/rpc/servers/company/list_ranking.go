package company

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *CompanyServer) ListRanking(ctx context.Context, _ *papi.Empty) (*papi.CompanyListRankingResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.CompanyListRankingResponse, error) {
		suid := viber.GetSuid(ctx).String()
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		company, err := opuser.FindUserCompany(ctx, suid)
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		totalPoint, err := companyTotalPoint(company)
		if err != nil {
			return nil, err
		}
		rank, err := opuser.CompanyBoard.Position(ctx, user.DivisionId, "", suid, totalPoint, nil)
		if err != nil {
			return nil, err
		}
		setting, err := opmaster.GameSetting(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.CompanyBoard.Leaders(ctx, user.DivisionId, "", 0, int(setting.CompanyRankingDisplayNum), nil)
		if err != nil {
			return nil, err
		}
		response := &papi.CompanyListRankingResponse{SelfRank: rank, SelfPoint: totalPoint, CommonResponse: viber.NewCommonResponse(nil)}
		for i, r := range rows {
			response.RankingInfos = append(response.RankingInfos, &papi.CompanyRankingInfo{UserId: r.PublicID, ManagerName: r.Name, EmblemId: r.EmblemID, CurrentRank: int32(i + 1), CurrentPoint: r.Score, CurrentEnjoyPoint: r.Enjoy, CurrentSalaryPoint: r.Salary, CurrentTrustPoint: r.Trust})
		}
		return response, nil

	})
}
