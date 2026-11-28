package opuser

import (
	"context"
	"errors"
	"fmt"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var ErrUserStorageNotEmpty = errors.New("user storage already contains records")

// ReadUserDocuments visits each registered collection in registry order and
// streams its documents in _id order. BSON values, binary subtypes, and numeric
// widths are preserved. The caller owns snapshot transactions and coordination
// with game requests. Each callback receives an independently owned byte slice.
func ReadUserDocuments(ctx context.Context, suid string, visit func(string, bson.Raw) error) error {
	if suid == "" || visit == nil {
		return errors.New("user ID and document callback are required")
	}
	for _, collection := range UserCollections() {
		if err := readUserCollection(ctx, collection, suid, visit); err != nil {
			return err
		}
	}
	return nil
}

func readUserCollection(ctx context.Context, collection UserCollection, suid string, visit func(string, bson.Raw) error) error {
	cursor, err := depot.User.Collection(collection.Name).Find(ctx,
		bson.M{collection.SUIDField: suid},
		options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetBatchSize(100),
	)
	if err != nil {
		return fmt.Errorf("read user collection %q: %w", collection.Name, err)
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		raw := append(bson.Raw(nil), cursor.Current...)
		if err := ValidateUserDocument(collection.Name, suid, raw); err != nil {
			return err
		}
		if err := visit(collection.Name, raw); err != nil {
			return err
		}
	}
	if err := cursor.Err(); err != nil {
		return fmt.Errorf("read user collection %q: %w", collection.Name, err)
	}
	return nil
}

// ValidateUserDocument accepts only known user collections and documents owned
// by the requested account. Duplicate top-level fields are rejected so MongoDB
// and the archive reader cannot disagree about ownership or document identity.
// _id may be absent for newly mapped official documents; native backups retain it.
func ValidateUserDocument(collection, suid string, raw bson.Raw) error {
	ownerField, err := userCollectionOwnerField(collection)
	if err != nil {
		return err
	}
	if suid == "" {
		return errors.New("user ID is required")
	}
	if err := raw.Validate(); err != nil {
		return fmt.Errorf("invalid BSON in user collection %q", collection)
	}
	elements, err := raw.Elements()
	if err != nil {
		return fmt.Errorf("invalid BSON in user collection %q", collection)
	}
	fields := make(map[string]bool, len(elements))
	for _, element := range elements {
		key := element.Key()
		if fields[key] {
			return fmt.Errorf("duplicate BSON field in user collection %q", collection)
		}
		fields[key] = true
	}
	owner, ok := raw.Lookup(ownerField).StringValueOK()
	if !ok || owner != suid {
		return fmt.Errorf("document ownership does not match user in collection %q", collection)
	}
	return nil
}

// InsertUserDocument never replaces existing data. The caller must check
// account-level collisions and wrap the complete import in a transaction.
func InsertUserDocument(ctx context.Context, collection, suid string, raw bson.Raw) error {
	if err := ValidateUserDocument(collection, suid, raw); err != nil {
		return err
	}
	if _, err := depot.User.Collection(collection).InsertOne(ctx, raw); err != nil {
		return fmt.Errorf("insert user collection %q: %w", collection, err)
	}
	return nil
}

// DeleteUserCollection is used only when replacing initialized defaults during
// a new official-account import. Ownership and the collection allowlist remain
// mandatory; the caller owns the surrounding import transaction.
func DeleteUserCollection(ctx context.Context, collection, suid string) error {
	ownerField, err := userCollectionOwnerField(collection)
	if err != nil {
		return err
	}
	if suid == "" {
		return errors.New("user ID is required")
	}
	return ucommon.Delete(ctx, collection, bson.M{ownerField: suid})
}

// CheckUserStorageEmpty also rejects orphaned records left without userAuth,
// rather than silently merging them into a newly restored account.
func CheckUserStorageEmpty(ctx context.Context, suid string) error {
	if suid == "" {
		return errors.New("user ID is required")
	}
	for _, collection := range UserCollections() {
		err := depot.User.Collection(collection.Name).FindOne(ctx,
			bson.M{collection.SUIDField: suid},
			options.FindOne().SetProjection(bson.M{"_id": 1}),
		).Err()
		if err == nil {
			return fmt.Errorf("%w in %q", ErrUserStorageNotEmpty, collection.Name)
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("check user collection %q: %w", collection.Name, err)
		}
	}
	return nil
}

// CheckUnregisteredUserCollections prevents a supposedly complete backup from
// silently omitting a collection added without updating the ownership registry.
// Run this outside a transaction: MongoDB does not allow listCollections inside
// a transaction. The application must already hold its offline ownership lock.
func CheckUnregisteredUserCollections(ctx context.Context, suid string) error {
	if suid == "" {
		return errors.New("user ID is required")
	}
	names, err := depot.User.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		return fmt.Errorf("list user collections: %w", err)
	}
	known := map[string]bool{uname.SocialFriend: true, uname.ShowcaseVote: true, uname.ShowcaseCursor: true, uname.SocialDaily: true}
	for _, collection := range UserCollections() {
		known[collection.Name] = true
	}
	for _, name := range names {
		if known[name] {
			continue
		}
		err := depot.User.Collection(name).FindOne(ctx,
			bson.M{"$or": bson.A{bson.M{suidField: suid}, bson.M{serverUserIDField: suid}}},
			options.FindOne().SetProjection(bson.M{"_id": 1}),
		).Err()
		if err == nil {
			return fmt.Errorf("unregistered user collection %q contains account data; update the collection registry before export", name)
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("inspect unregistered user collection %q: %w", name, err)
		}
	}
	return nil
}

func userCollectionOwnerField(name string) (string, error) {
	for _, collection := range UserCollections() {
		if collection.Name == name {
			return collection.SUIDField, nil
		}
	}
	return "", fmt.Errorf("unregistered user collection %q", name)
}
