package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jmaaarcus/forum/internal/config"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	Countries     = "countries"
	Regions       = "regions"
	Cities        = "cities"
	Users         = "users"
	OTPs          = "otps"
	Chats         = "chats"
	Messages      = "messages"
	Questions     = "questions"
	Answers       = "answers"
	ForumVotes    = "forum_votes"
	ForumComments = "forum_comments"
	QuestionViews = "question_views"
	AppMetadata   = "app_metadata"
)

type DB struct {
	Client      *mongo.Client
	Database    *mongo.Database
	Timeout     time.Duration
	FileTimeout time.Duration
}

func ConnectDatabase(_ ...bool) *DB {
	cfg := config.GetConfig()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.MongoConnectTimeoutSecs)*time.Second)
	defer cancel()
	clientOptions := options.Client().
		ApplyURI(cfg.MongoURI).
		SetAppName("forum-api").
		SetMinPoolSize(cfg.MongoMinPoolSize).
		SetMaxPoolSize(cfg.MongoMaxPoolSize).
		SetConnectTimeout(time.Duration(cfg.MongoConnectTimeoutSecs) * time.Second).
		SetServerSelectionTimeout(time.Duration(cfg.MongoConnectTimeoutSecs) * time.Second).
		SetRetryReads(true).
		SetRetryWrites(true)
	client, err := mongo.Connect(clientOptions)
	if err != nil {
		log.Fatalf("failed to connect to MongoDB: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		log.Fatalf("failed to ping MongoDB: %v", err)
	}
	db := &DB{
		Client:      client,
		Database:    client.Database(cfg.MongoDatabase),
		Timeout:     time.Duration(cfg.MongoRequestTimeoutSecs) * time.Second,
		FileTimeout: time.Duration(cfg.MongoFileTimeoutSecs) * time.Second,
	}
	// Data migrations run before unique indexes so legacy duplicate records cannot
	// prevent the hardened indexes from being created.
	if err := db.migrateUniqueQuestionViews(context.Background()); err != nil {
		log.Fatalf("failed to initialize unique question views: %v", err)
	}
	if err := db.migrateQuestionViewsByIP(context.Background()); err != nil {
		log.Fatalf("failed to migrate question views to IP counting: %v", err)
	}
	if err := db.migrateQuestionViewsToKeyedHashes(context.Background()); err != nil {
		log.Fatalf("failed to migrate question view privacy hashes: %v", err)
	}
	if err := db.invalidateLegacySessions(context.Background()); err != nil {
		log.Fatalf("failed to invalidate legacy sessions: %v", err)
	}
	if err := db.EnsureIndexes(context.Background()); err != nil {
		log.Fatalf("failed to create MongoDB indexes: %v", err)
	}
	log.Printf("Connected to MongoDB database %q", cfg.MongoDatabase)
	return db
}

func (db *DB) Collection(name string) *mongo.Collection { return db.Database.Collection(name) }
func (db *DB) Context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), db.Timeout)
}
func (db *DB) FileContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), db.FileTimeout)
}
func (db *DB) Close(ctx context.Context) error { return db.Client.Disconnect(ctx) }
func (db *DB) Ping(ctx context.Context) error  { return db.Client.Ping(ctx, nil) }

func (db *DB) EnsureIndexes(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	unique := true
	sparse := true
	indexes := map[string][]mongo.IndexModel{
		Users: {
			{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "username", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "access", Value: 1}}, Options: options.Index().SetUnique(unique).SetSparse(sparse)},
			{Keys: bson.D{{Key: "refresh", Value: 1}}, Options: options.Index().SetUnique(unique).SetSparse(sparse)},
			{Keys: bson.D{{Key: "created_at", Value: -1}}},
		},
		OTPs: {
			{Keys: bson.D{{Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "expires_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
		},
		Chats:    {{Keys: bson.D{{Key: "direct_key", Value: 1}}, Options: options.Index().SetUnique(unique).SetSparse(sparse)}, {Keys: bson.D{{Key: "owner_id", Value: 1}, {Key: "updated_at", Value: -1}}}, {Keys: bson.D{{Key: "user_ids", Value: 1}, {Key: "updated_at", Value: -1}}}},
		Messages: {{Keys: bson.D{{Key: "chat_id", Value: 1}, {Key: "created_at", Value: -1}}}, {Keys: bson.D{{Key: "sender_id", Value: 1}}}, {Keys: bson.D{{Key: "attachments.id", Value: 1}}, Options: options.Index().SetSparse(sparse)}},
		Questions: {
			{Keys: bson.D{{Key: "slug", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "last_activity_at", Value: -1}}},
			{Keys: bson.D{{Key: "title", Value: "text"}, {Key: "body", Value: "text"}, {Key: "tags", Value: "text"}}},
			{Keys: bson.D{{Key: "tags", Value: 1}, {Key: "last_activity_at", Value: -1}}},
			{Keys: bson.D{{Key: "created_at", Value: -1}}},
			{Keys: bson.D{{Key: "author_id", Value: 1}, {Key: "created_at", Value: -1}}},
			{Keys: bson.D{{Key: "score", Value: -1}, {Key: "created_at", Value: -1}}},
			{Keys: bson.D{{Key: "answer_count", Value: 1}, {Key: "created_at", Value: -1}}},
		},
		Answers: {
			{Keys: bson.D{{Key: "question_id", Value: 1}, {Key: "is_accepted", Value: -1}, {Key: "score", Value: -1}, {Key: "created_at", Value: 1}}},
			{Keys: bson.D{{Key: "author_id", Value: 1}, {Key: "created_at", Value: -1}}},
			{Keys: bson.D{{Key: "author_id", Value: 1}, {Key: "is_accepted", Value: 1}, {Key: "created_at", Value: -1}}},
		},
		ForumComments: {
			{Keys: bson.D{{Key: "question_id", Value: 1}, {Key: "created_at", Value: 1}}},
			{Keys: bson.D{{Key: "answer_id", Value: 1}, {Key: "created_at", Value: 1}}},
			{Keys: bson.D{{Key: "author_id", Value: 1}, {Key: "created_at", Value: -1}}},
			{Keys: bson.D{{Key: "parent_id", Value: 1}}},
			{Keys: bson.D{{Key: "ancestor_ids", Value: 1}}},
		},
		ForumVotes: {
			{Keys: bson.D{{Key: "target_key", Value: 1}, {Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "target", Value: 1}, {Key: "target_id", Value: 1}}},
		},
		QuestionViews: {
			{Keys: bson.D{{Key: "question_id", Value: 1}, {Key: "viewer_key", Value: 1}}, Options: options.Index().SetUnique(unique)},
			{Keys: bson.D{{Key: "question_id", Value: 1}, {Key: "created_at", Value: -1}}},
		},
		Cities:      {{Keys: bson.D{{Key: "name", Value: 1}}}},
		AppMetadata: {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(unique)}},
		"forum_uploads.files": {
			{Keys: bson.D{{Key: "metadata.owner_id", Value: 1}, {Key: "uploadDate", Value: -1}}},
			{Keys: bson.D{{Key: "metadata.purpose", Value: 1}, {Key: "uploadDate", Value: -1}}},
		},
	}
	for collection, models := range indexes {
		if len(models) == 0 {
			continue
		}
		if _, err := db.Collection(collection).Indexes().CreateMany(ctx, models); err != nil {
			return fmt.Errorf("%s indexes: %w", collection, err)
		}
	}
	return nil
}

func (db *DB) migrateUniqueQuestionViews(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	const migrationKey = "question_views_unique_v2"
	var marker struct {
		Key string `bson:"key"`
	}
	if db.Collection(AppMetadata).FindOne(ctx, bson.M{"key": migrationKey}).Decode(&marker) == nil {
		return nil
	}

	// This is a one-time correction for builds that counted every page load.
	// Reset only legacy questions, then restore any already-recorded unique views
	// from the question_views collection. Questions marked with mode 2 are left
	// untouched on future starts.
	result, err := db.Collection(Questions).UpdateMany(
		ctx,
		bson.M{"view_count_mode": bson.M{"$ne": 2}},
		bson.M{"$set": bson.M{"view_count": 0, "view_count_mode": 2}},
	)
	if err != nil {
		return err
	}
	if result.ModifiedCount == 0 {
		_, err = db.Collection(AppMetadata).UpdateOne(ctx, bson.M{"key": migrationKey}, bson.M{"$set": bson.M{"key": migrationKey, "completed_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
		return err
	}

	cursor, err := db.Collection(QuestionViews).Aggregate(ctx, mongo.Pipeline{
		{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$question_id"}, {Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}}}}},
	})
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	var rows []struct {
		QuestionID uuid.UUID `bson:"_id"`
		Count      int       `bson:"count"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return err
	}
	for _, row := range rows {
		if row.QuestionID == nil {
			continue
		}
		if _, err := db.Collection(Questions).UpdateByID(ctx, row.QuestionID, bson.M{"$set": bson.M{"view_count": row.Count, "view_count_mode": 2}}); err != nil {
			return fmt.Errorf("restore question %s view count: %w", row.QuestionID.String(), err)
		}
	}
	_, err = db.Collection(AppMetadata).UpdateOne(ctx, bson.M{"key": migrationKey}, bson.M{"$set": bson.M{"key": migrationKey, "completed_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return err
}

func (db *DB) migrateQuestionViewsByIP(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	const migrationKey = "question_views_by_ip_v3"
	var marker struct {
		Key string `bson:"key"`
	}
	if db.Collection(AppMetadata).FindOne(ctx, bson.M{"key": migrationKey, "completed_at": bson.M{"$exists": true}}).Decode(&marker) == nil {
		return nil
	}

	// Previous releases keyed anonymous views by a browser identifier and signed-in
	// views by account. Those records cannot be converted back to IP addresses, so
	// reset the counter once and start the IP-only series from a clean state.
	if _, err := db.Collection(QuestionViews).DeleteMany(ctx, bson.M{}); err != nil {
		return err
	}
	if _, err := db.Collection(Questions).UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"view_count": 0, "view_count_mode": 3}}); err != nil {
		return err
	}
	_, err := db.Collection(AppMetadata).UpdateOne(
		ctx,
		bson.M{"key": migrationKey},
		bson.M{"$set": bson.M{"key": migrationKey, "completed_at": time.Now().UTC()}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

func (db *DB) migrateQuestionViewsToKeyedHashes(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	const migrationKey = "question_views_hmac_v4"
	var marker struct {
		Key string `bson:"key"`
	}
	if db.Collection(AppMetadata).FindOne(ctx, bson.M{"key": migrationKey, "completed_at": bson.M{"$exists": true}}).Decode(&marker) == nil {
		return nil
	}
	// Existing plain SHA-256 identifiers cannot be safely converted to keyed
	// HMACs. Reset once so one IP cannot receive two records across formats.
	if _, err := db.Collection(QuestionViews).DeleteMany(ctx, bson.M{}); err != nil {
		return err
	}
	if _, err := db.Collection(Questions).UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"view_count": 0, "view_count_mode": 4}}); err != nil {
		return err
	}
	_, err := db.Collection(AppMetadata).UpdateOne(ctx, bson.M{"key": migrationKey}, bson.M{"$set": bson.M{"key": migrationKey, "completed_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return err
}

func (db *DB) invalidateLegacySessions(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	const migrationKey = "hashed_sessions_v1"
	var marker struct {
		Key string `bson:"key"`
	}
	if db.Collection(AppMetadata).FindOne(ctx, bson.M{"key": migrationKey, "completed_at": bson.M{"$exists": true}}).Decode(&marker) == nil {
		return nil
	}
	// Old releases stored bearer tokens directly. Invalidate them instead of
	// attempting to preserve sensitive plaintext session material.
	if _, err := db.Collection(Users).UpdateMany(ctx, bson.M{}, bson.M{"$unset": bson.M{"access": "", "refresh": ""}}); err != nil {
		return err
	}
	if _, err := db.Collection(OTPs).UpdateMany(ctx, bson.M{}, bson.M{"$unset": bson.M{"otp": "", "code": ""}}); err != nil {
		return err
	}
	_, err := db.Collection(AppMetadata).UpdateOne(ctx, bson.M{"key": migrationKey}, bson.M{"$set": bson.M{"key": migrationKey, "completed_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return err
}

func IsNotFound(err error) bool { return errors.Is(err, mongo.ErrNoDocuments) }

func (db *DB) FindOne(ctx context.Context, collection string, filter any, destination any, opts ...*options.FindOneOptionsBuilder) error {
	collectionRef := db.Collection(collection)
	if len(opts) > 0 && opts[0] != nil {
		return collectionRef.FindOne(ctx, filter, opts[0]).Decode(destination)
	}
	return collectionRef.FindOne(ctx, filter).Decode(destination)
}
func (db *DB) Insert(ctx context.Context, collection string, document any) error {
	_, err := db.Collection(collection).InsertOne(ctx, document)
	return err
}
func (db *DB) ReplaceByID(ctx context.Context, collection string, id any, document any) error {
	result, err := db.Collection(collection).ReplaceOne(ctx, bson.M{"_id": id}, document)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return nil
}
func (db *DB) UpdateByID(ctx context.Context, collection string, id any, update any) error {
	result, err := db.Collection(collection).UpdateByID(ctx, id, update)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return nil
}
func (db *DB) DeleteByID(ctx context.Context, collection string, id any) error {
	result, err := db.Collection(collection).DeleteOne(ctx, bson.M{"_id": id})
	if err != nil {
		return err
	}
	if result.DeletedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return nil
}
func (db *DB) DeleteMany(ctx context.Context, collection string, filter any) error {
	_, err := db.Collection(collection).DeleteMany(ctx, filter)
	return err
}
