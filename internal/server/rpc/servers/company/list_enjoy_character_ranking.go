package company

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *CompanyServer) ListEnjoyCharacterRanking(
	ctx context.Context,
	req *papi.CompanyListEnjoyCharacterRankingRequest,
) (*papi.CompanyListEnjoyCharacterRankingResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.CompanyListEnjoyCharacterRankingResponse, error) {
		if req.GetCharacterId() == "" {
			return nil, viber.InvalidArgumentf("characterId is required")
		}
		suid := viber.GetSuid(ctx).String()
		character, err := requireOwnedCompanyCharacter(ctx, suid, req.GetCharacterId())
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		rank, err := opuser.CharacterBoard.Position(ctx, user.DivisionId, req.CharacterId, suid, character.CompanyEnjoyPoint, nil)
		if err != nil {
			return nil, err
		}
		setting, err := opmaster.GameSetting(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.CharacterBoard.Leaders(ctx, user.DivisionId, req.CharacterId, 0, int(setting.CompanyEnjoyCharacterRankingDisplayNum), nil)
		if err != nil {
			return nil, err
		}
		response := &papi.CompanyListEnjoyCharacterRankingResponse{SelfRank: rank, SelfPoint: character.CompanyEnjoyPoint, CommonResponse: viber.NewCommonResponse(nil)}
		for i, r := range rows {
			response.RankingInfos = append(response.RankingInfos, &papi.CompanyEnjoyCharacterRankingInfo{UserId: r.PublicID, ManagerName: r.Name, EmblemId: r.EmblemID, CurrentRank: int32(i + 1), CurrentEnjoyPoint: r.Score})
		}
		return response, nil

	})
}
