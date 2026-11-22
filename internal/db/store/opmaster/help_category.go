package opmaster

import (
	"cmp"
	"context"
	"slices"

	"github.com/vertesan/solis-server/internal/db/model/master/mmodel"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster/internal/mcommon"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func FindHelpCategories(ctx context.Context, helpType penum.HelpType) ([]*pmaster.HelpCategory, error) {
	// Only Id is stored separately from the HelpCategory protobuf in MongoDB.
	categories, err := mcommon.FindMany[mmodel.HelpCategory, pmaster.HelpCategory](ctx, mname.HelpCategory, bson.D{})
	if err != nil {
		return nil, err
	}
	categories = slices.DeleteFunc(categories, func(category *pmaster.HelpCategory) bool {
		return category.Type != helpType
	})
	slices.SortFunc(categories, func(a, b *pmaster.HelpCategory) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.Id, b.Id))
	})
	return categories, nil
}
