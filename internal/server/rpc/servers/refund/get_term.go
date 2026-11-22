package refund

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
)

func (s *RefundServer) GetTerm(context.Context, *papi.Empty) (*papi.RefundGetTermResponse, error) {
	// Move the captured timetable forward 72 years, retaining its JST times and intervals.
	return &papi.RefundGetTermResponse{
		ShopInvalidStartDatetime: 4_065_476_400_000, // 2098-10-30 12:00:00 JST
		StartDatetime:            4_068_198_000_000, // 2098-12-01 00:00:00 JST
		EndDatetime:              4_076_017_199_000, // 2099-03-01 11:59:59 JST
	}, nil
}
