package master

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (s *MasterServer) Rule(context.Context, *papi.MasterRuleRequest) (*papi.MasterRuleResponse, error) {
	return &papi.MasterRuleResponse{}, nil
}
