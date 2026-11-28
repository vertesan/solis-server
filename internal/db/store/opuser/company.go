package opuser

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func FindUserCompany(ctx context.Context, suid string) (*ptransaction.UserCompany, error) {
	return ucommon.FindOne[ptransaction.UserCompany](
		ctx,
		uname.UserCompany,
		bson.M{"SUID": suid},
	)
}

func UpsertUserCompany(ctx context.Context, suid string, company *ptransaction.UserCompany) error {
	score, err := rankSum(company.EnjoyPoint, company.TrustPoint, company.SalaryPoint)
	if err != nil {
		return err
	}
	return upsertRanked(ctx, uname.UserCompany, suid, bson.M{"SUID": suid}, company, score)
}

func DeleteUserCompany(ctx context.Context, suid string) error {
	return ucommon.Delete(
		ctx,
		uname.UserCompany,
		bson.M{"SUID": suid},
	)
}
