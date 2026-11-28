package transaction

import "context"

// ReadSnapshot keeps a leaderboard page, the caller's position and replay or
// profile references on the same snapshot while scores change or accounts leave.
func ReadSnapshot[T any](ctx context.Context, read func(context.Context) (*T, error)) (*T, error) {
	var response *T
	err := WithTransaction(ctx, func(ctx context.Context) (any, error) { var err error; response, err = read(ctx); return nil, err })
	if err != nil {
		return nil, err
	}
	return response, nil
}
