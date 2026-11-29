package user

import (
	"context"
	"sync"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

var accountFiles = struct {
	sync.Mutex
	active map[string]chan struct{}
}{active: make(map[string]chan struct{})}

// LockAccountFiles coordinates operations that publish, remove, or snapshot a
// public user's photo directory and its associated database records. Only
// active accounts occupy a slot. Ordinary database-only gameplay can proceed.
func LockAccountFiles(ctx context.Context, publicID string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		accountFiles.Lock()
		done := accountFiles.active[publicID]
		if done == nil {
			done = make(chan struct{})
			accountFiles.active[publicID] = done
			accountFiles.Unlock()
			return func() {
				accountFiles.Lock()
				delete(accountFiles.active, publicID)
				close(done)
				accountFiles.Unlock()
			}, nil
		}
		accountFiles.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// LockExistingAccount resolves a server ID to the public photo directory and
// checks that the requested identity still owns it after taking the lock.
func LockExistingAccount(ctx context.Context, publicID, serverID string) (*umodel.UserAuth, func(), error) {
	if publicID == "" {
		auth, err := opuser.GetUserAuthByServerId(ctx, serverID)
		if err != nil {
			return nil, nil, err
		}
		publicID = auth.PublicUserId
	}
	release, err := LockAccountFiles(ctx, publicID)
	if err != nil {
		return nil, nil, err
	}
	auth, err := opuser.GetUserAuthByPublicId(ctx, publicID)
	if err == nil && serverID != "" && auth.ServerUserId != serverID {
		err = mongo.ErrNoDocuments
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	return auth, release, nil
}
