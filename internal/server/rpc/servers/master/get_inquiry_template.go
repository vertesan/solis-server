package master

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (s *MasterServer) GetInquiryTemplate(context.Context, *papi.MasterGetInquiryTemplateRequest) (*papi.MasterGetInquiryTemplateResponse, error) {
	return &papi.MasterGetInquiryTemplateResponse{}, nil
}
