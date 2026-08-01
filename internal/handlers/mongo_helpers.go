package handlers

import (
	"context"
	"strings"

	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func idKey(id uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func findCitiesByIDs(ctx context.Context, db *database.DB, ids []uuid.UUID) (map[string]models.City, error) {
	ids = uniqueIDs(ids)
	result := make(map[string]models.City, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	cursor, err := db.Collection(database.Cities).Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var cities []models.City
	if err := cursor.All(ctx, &cities); err != nil {
		return nil, err
	}

	regionIDs := make([]uuid.UUID, 0, len(cities))
	countryIDs := make([]uuid.UUID, 0, len(cities))
	for _, city := range cities {
		if city.RegionId != nil {
			regionIDs = append(regionIDs, *city.RegionId)
		}
		if city.CountryId != nil {
			countryIDs = append(countryIDs, city.CountryId)
		}
	}
	regions := make(map[string]models.Region, len(regionIDs))
	if len(regionIDs) > 0 {
		regionCursor, findErr := db.Collection(database.Regions).Find(ctx, bson.M{"_id": bson.M{"$in": uniqueIDs(regionIDs)}})
		if findErr != nil {
			return nil, findErr
		}
		var rows []models.Region
		if err := regionCursor.All(ctx, &rows); err != nil {
			_ = regionCursor.Close(ctx)
			return nil, err
		}
		_ = regionCursor.Close(ctx)
		for _, region := range rows {
			regions[region.ID.String()] = region
		}
	}
	countries := make(map[string]models.Country, len(countryIDs))
	if len(countryIDs) > 0 {
		countryCursor, findErr := db.Collection(database.Countries).Find(ctx, bson.M{"_id": bson.M{"$in": uniqueIDs(countryIDs)}})
		if findErr != nil {
			return nil, findErr
		}
		var rows []models.Country
		if err := countryCursor.All(ctx, &rows); err != nil {
			_ = countryCursor.Close(ctx)
			return nil, err
		}
		_ = countryCursor.Close(ctx)
		for _, country := range rows {
			countries[country.ID.String()] = country
		}
	}
	for i := range cities {
		if cities[i].RegionId != nil {
			if region, ok := regions[(*cities[i].RegionId).String()]; ok {
				cities[i].RegionObj = &region
			}
		}
		if cities[i].CountryId != nil {
			if country, ok := countries[cities[i].CountryId.String()]; ok {
				cities[i].CountryObj = country
			}
		}
		result[cities[i].ID.String()] = cities[i]
	}
	return result, nil
}

func findCity(ctx context.Context, db *database.DB, id *uuid.UUID) (*models.City, error) {
	if id == nil {
		return nil, nil
	}
	cities, err := findCitiesByIDs(ctx, db, []uuid.UUID{*id})
	if err != nil {
		return nil, err
	}
	city, ok := cities[(*id).String()]
	if !ok {
		return nil, mongo.ErrNoDocuments
	}
	return &city, nil
}

func hydrateUsers(ctx context.Context, db *database.DB, users []models.User) error {
	cityIDs := make([]uuid.UUID, 0, len(users))
	for _, user := range users {
		if user.CityId != nil {
			cityIDs = append(cityIDs, *user.CityId)
		}
	}
	cities, err := findCitiesByIDs(ctx, db, cityIDs)
	if err != nil {
		return err
	}
	for i := range users {
		if users[i].CityId != nil {
			if city, ok := cities[(*users[i].CityId).String()]; ok {
				users[i].CityObj = &city
			}
		}
	}
	return nil
}

func hydrateUser(ctx context.Context, db *database.DB, user *models.User) error {
	if user == nil || user.ID == nil {
		return nil
	}
	users := []models.User{*user}
	if err := hydrateUsers(ctx, db, users); err != nil {
		return err
	}
	*user = users[0]
	return nil
}

func findUserByUsername(ctx context.Context, db *database.DB, username string) (models.User, error) {
	var user models.User
	err := db.FindOne(ctx, database.Users, bson.M{"username": strings.ToLower(strings.TrimSpace(username))}, &user)
	if err != nil {
		return user, err
	}
	return user, hydrateUser(ctx, db, &user)
}

func findUsersByIDs(ctx context.Context, db *database.DB, ids []uuid.UUID) ([]models.User, error) {
	if len(ids) == 0 {
		return []models.User{}, nil
	}
	cursor, err := db.Collection(database.Users).Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var found []models.User
	if err := cursor.All(ctx, &found); err != nil {
		return nil, err
	}
	if err := hydrateUsers(ctx, db, found); err != nil {
		return nil, err
	}
	byID := make(map[string]models.User, len(found))
	for _, u := range found {
		byID[idKey(u.ID)] = u
	}
	ordered := make([]models.User, 0, len(ids))
	for _, id := range ids {
		if u, ok := byID[idKey(id)]; ok {
			ordered = append(ordered, u)
		}
	}
	return ordered, nil
}

func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[string]struct{}, len(ids))
	result := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == nil {
			continue
		}
		key := id.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, id)
	}
	return result
}

func findUsersLiteByIDs(ctx context.Context, db *database.DB, ids []uuid.UUID) (map[string]models.User, error) {
	ids = uniqueIDs(ids)
	result := make(map[string]models.User, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	cursor, err := db.Collection(database.Users).Find(
		ctx,
		bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{
			"_id": 1, "first_name": 1, "last_name": 1, "username": 1,
			"profile_avatar": 1,
		}),
	)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var users []models.User
	if err := cursor.All(ctx, &users); err != nil {
		return nil, err
	}
	for _, user := range users {
		result[user.ID.String()] = user
	}
	return result, nil
}

func hydrateChats(ctx context.Context, db *database.DB, chats []models.Chat, members bool) error {
	userIDs := make([]uuid.UUID, 0, len(chats)*2)
	for _, chat := range chats {
		userIDs = append(userIDs, chat.OwnerID)
		if members {
			userIDs = append(userIDs, chat.UserIDs...)
		}
	}
	users, err := findUsersLiteByIDs(ctx, db, userIDs)
	if err != nil {
		return err
	}
	for i := range chats {
		if owner, ok := users[chats[i].OwnerID.String()]; ok {
			chats[i].OwnerObj = owner
		}
		if members {
			chats[i].UserObjs = make([]models.User, 0, len(chats[i].UserIDs))
			for _, id := range chats[i].UserIDs {
				if member, ok := users[id.String()]; ok {
					chats[i].UserObjs = append(chats[i].UserObjs, member)
				}
			}
		}
	}
	return nil
}

func hydrateMessages(ctx context.Context, db *database.DB, messages []models.Message) error {
	userIDs := make([]uuid.UUID, 0, len(messages))
	for _, message := range messages {
		userIDs = append(userIDs, message.SenderID)
	}
	users, err := findUsersLiteByIDs(ctx, db, userIDs)
	if err != nil {
		return err
	}
	for i := range messages {
		if sender, ok := users[messages[i].SenderID.String()]; ok {
			messages[i].SenderObj = sender
		}
	}
	return nil
}

func attachLatestMessages(ctx context.Context, db *database.DB, chats []models.Chat) error {
	if len(chats) == 0 {
		return nil
	}
	chatIDs := make([]uuid.UUID, 0, len(chats))
	for _, chat := range chats {
		chatIDs = append(chatIDs, chat.ID)
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.D{{Key: "chat_id", Value: bson.D{{Key: "$in", Value: chatIDs}}}}}},
		{{Key: "$sort", Value: bson.D{{Key: "chat_id", Value: 1}, {Key: "created_at", Value: -1}}}},
		{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$chat_id"}, {Key: "message", Value: bson.D{{Key: "$first", Value: "$$ROOT"}}}}}},
	}
	cursor, err := db.Collection(database.Messages).Aggregate(ctx, pipeline)
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	var rows []struct {
		ChatID  uuid.UUID      `bson:"_id"`
		Message models.Message `bson:"message"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return err
	}
	messages := make([]models.Message, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, row.Message)
	}
	if err := hydrateMessages(ctx, db, messages); err != nil {
		return err
	}
	byChat := make(map[string]models.Message, len(messages))
	for _, message := range messages {
		byChat[message.ChatID.String()] = message
	}
	for i := range chats {
		if message, ok := byChat[chats[i].ID.String()]; ok {
			chats[i].Messages = []models.Message{message}
		}
	}
	return nil
}

func hydrateChat(ctx context.Context, db *database.DB, chat *models.Chat, members bool) error {
	if chat == nil {
		return nil
	}
	items := []models.Chat{*chat}
	if err := hydrateChats(ctx, db, items, members); err != nil {
		return err
	}
	*chat = items[0]
	return nil
}
func hydrateMessage(ctx context.Context, db *database.DB, message *models.Message, includeChat bool) error {
	if message == nil {
		return nil
	}
	items := []models.Message{*message}
	if err := hydrateMessages(ctx, db, items); err != nil {
		return err
	}
	*message = items[0]
	if includeChat {
		var chat models.Chat
		if err := db.FindOne(ctx, database.Chats, bson.M{"_id": message.ChatID}, &chat); err == nil {
			_ = hydrateChat(ctx, db, &chat, true)
			message.ChatObj = chat
		}
	}
	return nil
}

func findManyUsers(ctx context.Context, db *database.DB, filter any, sortDoc bson.D) ([]models.User, error) {
	opts := options.Find()
	if len(sortDoc) > 0 {
		opts.SetSort(sortDoc)
	}
	cur, err := db.Collection(database.Users).Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var users []models.User
	if err := cur.All(ctx, &users); err != nil {
		return nil, err
	}
	return users, hydrateUsers(ctx, db, users)
}

var _ = mongo.ErrNoDocuments

func HydrateUsers(ctx context.Context, db *database.DB, users []models.User) error {
	return hydrateUsers(ctx, db, users)
}
func HydrateCity(ctx context.Context, db *database.DB, city *models.City) error {
	loaded, err := findCity(ctx, db, &city.ID)
	if err != nil || loaded == nil {
		return err
	}
	*city = *loaded
	return nil
}
func FindUserByUsername(ctx context.Context, db *database.DB, username string) (models.User, error) {
	return findUserByUsername(ctx, db, username)
}
