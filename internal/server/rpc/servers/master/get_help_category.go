package master

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (s *MasterServer) GetHelpCategory(ctx context.Context, req *papi.MasterGetHelpCategoryRequest) (*papi.MasterGetHelpCategoryResponse, error) {
	categories, err := opmaster.FindHelpCategories(ctx, req.GetHelpType())
	if err != nil {
		return nil, err
	}
	return &papi.MasterGetHelpCategoryResponse{HelpCategories: categories}, nil
}
