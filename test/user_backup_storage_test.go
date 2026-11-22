package test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestUserBackupDocumentValidation(t *testing.T) {
	collections := opuser.UserCollections()
	seen := make(map[string]bool)
	for _, collection := range collections {
		if seen[collection.Name] || collection.Name == "" || collection.SUIDField == "" {
			t.Fatalf("invalid user collection registry entry: %+v", collection)
		}
		seen[collection.Name] = true
		raw := backupTestBSON(t, bson.D{{Key: collection.SUIDField, Value: testConfig.TestUserSuid}})
		if err := opuser.ValidateUserDocument(collection.Name, testConfig.TestUserSuid, raw); err != nil {
			t.Fatalf("registered collection %s rejected: %v", collection.Name, err)
		}
	}
	collections[0].Name = "changed-by-caller"
	if opuser.UserCollections()[0].Name == collections[0].Name {
		t.Fatal("collection registry was mutated through its returned slice")
	}

	cases := []struct {
		name, collection, suid string
		raw                    bson.Raw
	}{
		{name: "unknown collection", collection: "not-a-user-collection", suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: testConfig.TestUserSuid}})},
		{name: "empty owner", collection: uname.UserItem, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: ""}})},
		{name: "foreign owner", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: "not-the-test-user"}})},
		{name: "numeric owner", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: int64(0)}})},
		{name: "missing owner", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "data", Value: bson.D{}}})},
		{name: "wrong auth owner field", collection: uname.UserAuth, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: testConfig.TestUserSuid}})},
		{name: "duplicate owner", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "SUID", Value: testConfig.TestUserSuid}, {Key: "SUID", Value: "other"}})},
		{name: "duplicate ID", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: backupTestBSON(t, bson.D{{Key: "_id", Value: "first"}, {Key: "_id", Value: "second"}, {Key: "SUID", Value: testConfig.TestUserSuid}})},
		{name: "malformed BSON", collection: uname.UserItem, suid: testConfig.TestUserSuid, raw: bson.Raw{5, 0, 0, 0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := opuser.ValidateUserDocument(tc.collection, tc.suid, tc.raw); err == nil {
				t.Fatal("invalid user document was accepted")
			}
		})
	}
}

// All temporary records belong to testConfig's user and live inside a transaction
// deliberately aborted by a duplicate insert. No new account or committed writes
// are needed, and the preexisting test user's complete data remains unchanged.
func TestUserBackupStorageRollbackScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	suid := testConfig.TestUserSuid
	before := backupStorageDigest(t, ctx, suid)
	first := backupTestBSON(t, bson.D{
		{Key: "_id", Value: "backup-test:" + suid + ":a"},
		{Key: "SUID", Value: suid},
		{Key: "int64", Value: int64(math.MaxInt64)},
		{Key: "int32", Value: int32(math.MinInt32)},
		{Key: "binary", Value: bson.Binary{Subtype: 0x80, Data: []byte{0, 1, 2, 255}}},
		{Key: "date", Value: bson.DateTime(1234567890123)},
		{Key: "timestamp", Value: bson.Timestamp{T: 123, I: 456}},
		{Key: "objectId", Value: bson.NewObjectID()},
		{Key: "nested", Value: bson.D{{Key: "array", Value: bson.A{nil, true, "value", int64(math.MinInt64)}}}},
	})
	second := backupTestBSON(t, bson.D{
		{Key: "_id", Value: "backup-test:" + suid + ":b"},
		{Key: "SUID", Value: suid},
		{Key: "value", Value: "second record"},
	})
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.DeleteAllUserData(ctx, suid); err != nil {
			return nil, err
		}
		if err := opuser.CheckUserStorageEmpty(ctx, suid); err != nil {
			return nil, err
		}
		// Insert in reverse order to verify deterministic export ordering.
		for _, raw := range []bson.Raw{second, first} {
			if err := opuser.InsertUserDocument(ctx, uname.UserAppRequest, suid, raw); err != nil {
				return nil, err
			}
		}
		if err := opuser.CheckUserStorageEmpty(ctx, suid); !errors.Is(err, opuser.ErrUserStorageNotEmpty) {
			return nil, fmt.Errorf("populated storage was not rejected: %v", err)
		}
		var rows []bson.Raw
		if err := opuser.ReadUserDocuments(ctx, suid, func(collection string, raw bson.Raw) error {
			if collection != uname.UserAppRequest {
				return fmt.Errorf("unexpected user collection %q", collection)
			}
			rows = append(rows, raw)
			return nil
		}); err != nil {
			return nil, err
		}
		if len(rows) != 2 || !bytes.Equal(rows[0], first) || !bytes.Equal(rows[1], second) {
			return nil, errors.New("export changed BSON contents, order, or retained cursor bytes")
		}
		stop := errors.New("stop export")
		calls := 0
		if err := opuser.ReadUserDocuments(ctx, suid, func(string, bson.Raw) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
			return nil, fmt.Errorf("callback failure did not stop export: calls=%d error=%v", calls, err)
		}
		if err := opuser.DeleteUserCollection(ctx, uname.UserAppRequest, suid); err != nil {
			return nil, err
		}
		if err := opuser.CheckUserStorageEmpty(ctx, suid); err != nil {
			return nil, err
		}
		if err := opuser.InsertUserDocument(ctx, uname.UserAppRequest, suid, first); err != nil {
			return nil, err
		}
		return nil, opuser.InsertUserDocument(ctx, uname.UserAppRequest, suid, first)
	})
	if !mongo.IsDuplicateKeyError(err) {
		t.Fatalf("duplicate insertion should abort the transaction: %v", err)
	}
	if after := backupStorageDigest(t, ctx, suid); before != after {
		t.Fatal("rolled-back import changed preexisting user data")
	}
}

func backupTestBSON(t *testing.T, value bson.D) bson.Raw {
	returnValue, err := bson.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(returnValue)
}

func backupStorageDigest(t *testing.T, ctx context.Context, suid string) [32]byte {
	t.Helper()
	hash := sha256.New()
	if err := opuser.ReadUserDocuments(ctx, suid, func(collection string, raw bson.Raw) error {
		hash.Write([]byte(collection))
		hash.Write([]byte{0})
		hash.Write(raw)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return [32]byte(hash.Sum(nil))
}
