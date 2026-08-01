package handlers

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/models/choices"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type ChatManager struct{}

func (obj ChatManager) GetUserChatsQuery(db *database.DB, user models.User) *paginator.MongoQuery {
	return &paginator.MongoQuery{Collection: db.Collection(database.Chats), Filter: bson.M{"$or": bson.A{bson.M{"owner_id": user.ID}, bson.M{"user_ids": user.ID}}}, Options: options.Find().SetSort(bson.D{{Key: "updated_at", Value: -1}}), After: func(ctx context.Context, d any) error {
		items := d.(*[]models.Chat)
		if err := hydrateChats(ctx, db, *items, false); err != nil {
			return err
		}
		return attachLatestMessages(ctx, db, *items)
	}}
}
func (obj ChatManager) GetByID(db *database.DB, id uuid.UUID) models.Chat {
	ctx, cancel := db.Context()
	defer cancel()
	var chat models.Chat
	if db.FindOne(ctx, database.Chats, bson.M{"_id": id}, &chat) != nil {
		return models.Chat{}
	}
	_ = hydrateChat(ctx, db, &chat, true)
	return chat
}
func (obj ChatManager) UserIsMember(chat models.Chat, target models.User) bool {
	for _, id := range chat.UserIDs {
		if id.String() == target.ID.String() {
			return true
		}
	}
	for _, u := range chat.UserObjs {
		if u.ID.String() == target.ID.String() {
			return true
		}
	}
	return false
}
func DirectMessageKey(first, second uuid.UUID) string {
	ids := []string{first.String(), second.String()}
	sort.Strings(ids)
	return ids[0] + ":" + ids[1]
}
func (obj ChatManager) GetDMChat(db *database.DB, user, recipient models.User) models.Chat {
	ctx, cancel := db.Context()
	defer cancel()
	var chat models.Chat
	if db.FindOne(ctx, database.Chats, bson.M{"ctype": choices.CDM, "direct_key": DirectMessageKey(user.ID, recipient.ID)}, &chat) != nil {
		return models.Chat{}
	}
	_ = hydrateChat(ctx, db, &chat, true)
	return chat
}
func (obj ChatManager) Create(db *database.DB, owner models.User, ctype choices.ChatTypeChoice, recipientsOpts ...[]models.User) (models.Chat, error) {
	chat := models.Chat{BaseModel: models.NewBaseModel(), Ctype: ctype, OwnerID: owner.ID, OwnerObj: owner, UserIDs: []uuid.UUID{}}
	if len(recipientsOpts) > 0 {
		chat.UserObjs = recipientsOpts[0]
		for _, u := range recipientsOpts[0] {
			chat.UserIDs = append(chat.UserIDs, u.ID)
		}
	}
	if ctype == choices.CDM && len(chat.UserIDs) == 1 {
		k := DirectMessageKey(owner.ID, chat.UserIDs[0])
		chat.DirectKey = &k
	}
	ctx, cancel := db.Context()
	defer cancel()
	return chat, db.Insert(ctx, database.Chats, &chat)
}
func (obj ChatManager) CreateGroup(db *database.DB, owner models.User, users []models.User, data schemas.GroupChatCreateSchema) models.Chat {
	chat := models.Chat{BaseModel: models.NewBaseModel(), OwnerID: owner.ID, OwnerObj: owner, Name: &data.Name, Description: data.Description, Ctype: choices.CGROUP, UserObjs: users, UserIDs: []uuid.UUID{}}
	for _, u := range users {
		chat.UserIDs = append(chat.UserIDs, u.ID)
	}
	ctx, cancel := db.Context()
	defer cancel()
	if db.Insert(ctx, database.Chats, &chat) != nil {
		return models.Chat{}
	}
	return chat
}
func (obj ChatManager) GetByUsernames(db *database.DB, usernames []string, excludeOpts ...uuid.UUID) []models.User {
	normalized := make([]string, 0, len(usernames))
	for _, v := range usernames {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			normalized = append(normalized, v)
		}
	}
	if len(normalized) == 0 {
		return []models.User{}
	}
	filter := bson.M{"username": bson.M{"$in": normalized}}
	if len(excludeOpts) > 0 {
		filter["_id"] = bson.M{"$ne": excludeOpts[0]}
	}
	ctx, cancel := db.Context()
	defer cancel()
	users, _ := findManyUsers(ctx, db, filter, nil)
	return users
}
func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, v := range ids {
		if v.String() == id.String() {
			return true
		}
	}
	return false
}
func removeIDs(ids []uuid.UUID, remove map[string]struct{}) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, ok := remove[id.String()]; !ok {
			out = append(out, id)
		}
	}
	return out
}
func (obj ChatManager) UsernamesToAddAndRemoveValidations(db *database.DB, chat *models.Chat, add, remove *[]string) (*models.Chat, *utils.ErrorResponse) {
	existing := append([]uuid.UUID(nil), chat.UserIDs...)
	toAdd := []models.User{}
	if add != nil {
		candidates := obj.GetByUsernames(db, *add, chat.OwnerID)
		for _, u := range candidates {
			if !containsID(existing, u.ID) {
				toAdd = append(toAdd, u)
				existing = append(existing, u.ID)
			}
		}
	}
	removeSet := map[string]struct{}{}
	if remove != nil {
		if len(existing) < 1 {
			e := utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid Entry", map[string]string{"usernames_to_remove": "No users to remove"})
			return nil, &e
		}
		for _, u := range obj.GetByUsernames(db, *remove) {
			if u.ID.String() != chat.OwnerID.String() && containsID(existing, u.ID) {
				removeSet[u.ID.String()] = struct{}{}
			}
		}
		existing = removeIDs(existing, removeSet)
	}
	max := config.GetConfig().MaxUsersInGroup
	if max <= 0 {
		max = 99
	}
	if len(existing) > max {
		e := utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid Entry", map[string]string{"usernames_to_add": fmt.Sprintf("%d users limit reached", max)})
		return nil, &e
	}
	chat.UserIDs = existing
	ctx, cancel := db.Context()
	defer cancel()
	members, err := findUsersByIDs(ctx, db, existing)
	if err != nil {
		e := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update members")
		return nil, &e
	}
	chat.UserObjs = members
	return chat, nil
}
func (obj ChatManager) UpdateGroup(db *database.DB, chat *models.Chat, data schemas.GroupChatInputSchema) (*models.Chat, *utils.ErrorResponse) {
	if data.Name != nil {
		chat.Name = data.Name
	}
	if data.Description != nil {
		chat.Description = data.Description
	}
	var e *utils.ErrorResponse
	chat, e = obj.UsernamesToAddAndRemoveValidations(db, chat, data.UsernamesToAdd, data.UsernamesToRemove)
	if e != nil {
		return nil, e
	}
	ctx, cancel := db.Context()
	defer cancel()
	chat.UpdatedAt = time.Now().UTC()
	if db.ReplaceByID(ctx, database.Chats, chat.ID, chat) != nil {
		x := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update chat")
		return nil, &x
	}
	return chat, nil
}
func membershipFilter(user models.User, id uuid.UUID) bson.M {
	return bson.M{"_id": id, "$or": bson.A{bson.M{"owner_id": user.ID}, bson.M{"user_ids": user.ID}}}
}
func (obj ChatManager) GetSingleUserChat(db *database.DB, user models.User, id uuid.UUID) models.Chat {
	ctx, cancel := db.Context()
	defer cancel()
	var chat models.Chat
	if db.FindOne(ctx, database.Chats, membershipFilter(user, id), &chat) != nil {
		return models.Chat{}
	}
	return chat
}
func (obj ChatManager) GetSingleUserChatDetails(db *database.DB, user models.User, id uuid.UUID) models.Chat {
	chat := obj.GetSingleUserChat(db, user, id)
	if chat.ID == nil {
		return chat
	}
	ctx, cancel := db.Context()
	defer cancel()
	_ = hydrateChat(ctx, db, &chat, true)
	return chat
}
func (obj ChatManager) GetUserGroup(db *database.DB, user models.User, id uuid.UUID, detailedOpts ...bool) models.Chat {
	ctx, cancel := db.Context()
	defer cancel()
	var chat models.Chat
	if db.FindOne(ctx, database.Chats, bson.M{"_id": id, "owner_id": user.ID, "ctype": choices.CGROUP}, &chat) != nil {
		return models.Chat{}
	}
	if len(detailedOpts) > 0 {
		_ = hydrateChat(ctx, db, &chat, true)
	}
	return chat
}
func (obj ChatManager) GetMessagesCount(db *database.DB, chatID uuid.UUID) (int64, error) {
	ctx, cancel := db.Context()
	defer cancel()
	return db.Collection(database.Messages).CountDocuments(ctx, bson.M{"chat_id": chatID})
}

type MessageManager struct{}

func (obj MessageManager) GetChatMessagesQuery(db *database.DB, chatID uuid.UUID) *paginator.MongoQuery {
	return &paginator.MongoQuery{Collection: db.Collection(database.Messages), Filter: bson.M{"chat_id": chatID}, Options: options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}), After: func(ctx context.Context, d any) error {
		return hydrateMessages(ctx, db, *d.(*[]models.Message))
	}}
}
func (obj MessageManager) Create(db *database.DB, sender models.User, chat models.Chat, text *string) models.Message {
	m := models.Message{BaseModel: models.NewBaseModel(), SenderID: sender.ID, SenderObj: sender, ChatID: chat.ID, ChatObj: chat, Text: text}
	ctx, cancel := db.Context()
	defer cancel()
	if db.Insert(ctx, database.Messages, &m) != nil {
		return models.Message{}
	}
	if err := db.UpdateByID(ctx, database.Chats, chat.ID, bson.M{"$set": bson.M{"updated_at": m.CreatedAt}}); err != nil {
		if rollbackErr := db.DeleteByID(ctx, database.Messages, m.ID); rollbackErr != nil {
			log.Printf("rollback message %s after chat activity failure: %v", m.ID.String(), rollbackErr)
		}
		return models.Message{}
	}
	return m
}
func (obj MessageManager) GetUserMessage(db *database.DB, user models.User, id uuid.UUID) models.Message {
	ctx, cancel := db.Context()
	defer cancel()
	var m models.Message
	if db.FindOne(ctx, database.Messages, bson.M{"_id": id, "sender_id": user.ID}, &m) != nil {
		return models.Message{}
	}
	_ = hydrateMessage(ctx, db, &m, true)
	return m
}
func (obj MessageManager) Update(db *database.DB, m models.Message, text string) models.Message {
	ctx, cancel := db.Context()
	defer cancel()
	previous := m
	m.Text = &text
	m.UpdatedAt = time.Now().UTC()
	if db.ReplaceByID(ctx, database.Messages, m.ID, &m) != nil {
		return models.Message{}
	}
	if err := db.UpdateByID(ctx, database.Chats, m.ChatID, bson.M{"$set": bson.M{"updated_at": m.UpdatedAt}}); err != nil {
		if rollbackErr := db.ReplaceByID(ctx, database.Messages, previous.ID, &previous); rollbackErr != nil {
			log.Printf("restore message %s after chat activity failure: %v", previous.ID.String(), rollbackErr)
		}
		return models.Message{}
	}
	return m
}
func (obj MessageManager) GetByID(db *database.DB, id uuid.UUID) models.Message {
	ctx, cancel := db.Context()
	defer cancel()
	var m models.Message
	if db.FindOne(ctx, database.Messages, bson.M{"_id": id}, &m) != nil {
		return models.Message{}
	}
	_ = hydrateMessage(ctx, db, &m, true)
	return m
}
