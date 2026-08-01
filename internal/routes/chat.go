package routes

import (
	"log"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/handlers"
	messenger "github.com/jmaaarcus/forum/internal/message"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/models/choices"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	chatManager    = handlers.ChatManager{}
	messageManager = handlers.MessageManager{}
)

func normalizedUsernames(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func (endpoint Endpoint) RetrieveUserChats(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	chats := []models.Chat{}
	query := chatManager.GetUserChatsQuery(db, *user)
	paginatedData, paginationErr := paginator.PaginateDB(query, c, &chats, paginator.Options{DefaultPageSize: 25, MaxPageSize: 100})
	if paginationErr != nil {
		return c.Status(paginator.ErrorStatus(paginationErr)).JSON(paginationErr)
	}
	response := schemas.ChatsResponseSchema{
		ResponseSchema: middleware.OKResponse("Chats fetched"),
		Data: schemas.ChatsResponseDataSchema{
			PaginatedResponseDataSchema: *paginatedData,
			Items:                       chats,
		}.Init(),
	}
	return c.Status(200).JSON(response)
}

func (endpoint Endpoint) SendMessage(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	data := schemas.MessageCreateSchema{}

	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	chatID := data.ChatID
	username := data.Username

	var chat models.Chat
	if chatID == nil {
		// create a new chat inbox with current user and recipient user
		ctx, cancel := db.Context()
		recipientUser, findErr := handlers.FindUserByUsername(ctx, db, *username)
		cancel()

		if findErr != nil || recipientUser.ID == nil {
			data := map[string]string{
				"username": "No user with that username",
			}
			return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid entry", data))
		}

		if recipientUser.ID.String() == user.ID.String() {
			data := map[string]string{"username": "You cannot create a direct-message chat with yourself"}
			return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid entry", data))
		}

		chat = chatManager.GetDMChat(db, *user, recipientUser)
		if chat.ID == nil {
			var createErr error
			chat, createErr = chatManager.Create(db, *user, choices.CDM, []models.User{recipientUser})
			if createErr != nil {
				// A concurrent request may have created the unique DM first.
				chat = chatManager.GetDMChat(db, *user, recipientUser)
				if chat.ID == nil {
					return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create chat"))
				}
			}
		}
	} else {
		// get the chat with chat id and check if the current user is the owner or the recipient
		chat = chatManager.GetSingleUserChat(db, *user, *chatID)

		if chat.ID == nil {
			return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User has no chat with that ID"))
		}
	}

	message := messageManager.Create(db, *user, chat, data.Text)
	if message.ID == nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to send message"))
	}
	messenger.BroadcastMessageCreated(message)
	response := schemas.MessageCreateResponseSchema{
		ResponseSchema: middleware.OKResponse("Message sent"),
		Data:           message.Init(),
	}
	return c.Status(201).JSON(response)
}

func (endpoint Endpoint) RetrieveMessages(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	chatID, err := utils.ParseUUID(c.Params("chat_id"))

	if err != nil {
		return c.Status(400).JSON(err)
	}

	chat := chatManager.GetSingleUserChatDetails(db, *user, *chatID)

	if chat.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User has no chat with that ID"))
	}

	messages := []models.Message{}
	query := messageManager.GetChatMessagesQuery(db, chat.ID)
	paginatedData, paginationErr := paginator.PaginateDB(query, c, &messages, paginator.Options{DefaultPageSize: 50, MaxPageSize: 200})
	if paginationErr != nil {
		return c.Status(paginator.ErrorStatus(paginationErr)).JSON(paginationErr)
	}
	chat.Messages = nil
	response := schemas.ChatResponseSchema{
		ResponseSchema: middleware.OKResponse("Messages fetched"),
		Data: schemas.MessagesSchema{
			Chat: chat,
			Messages: schemas.MessagesResponseDataSchema{
				PaginatedResponseDataSchema: *paginatedData,
				Items:                       messages,
			}.Init(),
		}.Init(),
	}
	return c.Status(200).JSON(response)
}

func (endpoint Endpoint) UpdateGroupChat(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	chatID, err := utils.ParseUUID(c.Params("chat_id"))

	if err != nil {
		return c.Status(400).JSON(err)
	}

	data := schemas.GroupChatInputSchema{}

	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	chat := chatManager.GetUserGroup(db, *user, *chatID, true)

	if chat.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User owns no group chat with that ID"))
	}

	var errData *utils.ErrorResponse
	updatedChat, errData := chatManager.UpdateGroup(db, &chat, data)

	if errData != nil {
		status := fiber.StatusUnprocessableEntity
		if errData.Code == utils.ERR_SERVER_ERROR {
			status = fiber.StatusInternalServerError
		}
		return c.Status(status).JSON(errData)
	}

	response := schemas.GroupChatInputResponseSchema{
		ResponseSchema: middleware.OKResponse("Chat updated"),
		Data:           updatedChat.Init(),
	}
	return c.Status(200).JSON(response)
}

func (endpoint Endpoint) DeleteGroupChat(c *fiber.Ctx) error {
	db := endpoint.DB
	chatID, err := utils.ParseUUID(c.Params("chat_id"))

	if err != nil {
		return c.Status(400).JSON(err)
	}

	user := middleware.RequestUser(c)
	chat := chatManager.GetUserGroup(db, *user, *chatID)

	if chat.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User owns no group chat with that ID"))
	}

	ctx, cancel := db.Context()
	defer cancel()
	if err := deleteChatCascade(ctx, db, chat); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete group chat"))
	}
	return c.Status(200).JSON(middleware.OKResponse("Group Chat Deleted"))
}

func (endpoint Endpoint) UpdateMessage(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	messageID, err := utils.ParseUUID(c.Params("message_id"))

	if err != nil {
		return c.Status(400).JSON(err)
	}

	message := messageManager.GetUserMessage(db, *user, *messageID)

	if message.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User has no message with that ID"))
	}

	data := schemas.MessageUpdateSchema{}

	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	message = messageManager.Update(db, message, data.Text)
	if message.ID == nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update message"))
	}
	messenger.BroadcastMessageUpdated(message)
	response := schemas.MessageCreateResponseSchema{
		ResponseSchema: middleware.OKResponse("Message updated"),
		Data:           message.Init(),
	}
	return c.Status(200).JSON(response)
}

func (endpoint Endpoint) DeleteMessage(c *fiber.Ctx) error {
	db := endpoint.DB
	messageID, err := utils.ParseUUID(c.Params("message_id"))

	if err != nil {
		return c.Status(400).JSON(err)
	}

	user := middleware.RequestUser(c)
	message := messageManager.GetUserMessage(db, *user, *messageID)

	if message.ID == nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "User has no message with that ID"))
	}

	chat := message.ChatObj
	messagesCount, countErr := chatManager.GetMessagesCount(db, chat.ID)
	if countErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to inspect chat messages"))
	}
	ctx, cancel := db.Context()
	defer cancel()
	var deleteErr error
	if messagesCount == 1 && chat.Ctype == choices.CDM {
		deleteErr = deleteChatCascade(ctx, db, chat)
	} else {
		deleteErr = db.DeleteByID(ctx, database.Messages, message.ID)
		if deleteErr == nil {
			if cleanupErr := storage.DeleteAttachments(ctx, db, message.Attachments); cleanupErr != nil {
				log.Printf("delete message %s attachments: %v", message.ID.String(), cleanupErr)
			}
		}
	}
	if deleteErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete message"))
	}
	messenger.BroadcastMessageDeletion(chat.ID, message.ID)

	return c.Status(200).JSON(middleware.OKResponse("Message Deleted"))
}

func (endpoint Endpoint) CreateGroupChat(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	data := schemas.GroupChatCreateSchema{}

	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	requestedUsernames := normalizedUsernames(data.UsernamesToAdd)
	usersToAdd := chatManager.GetByUsernames(db, requestedUsernames, user.ID)
	found := make(map[string]struct{}, len(usersToAdd))
	for _, member := range usersToAdd {
		found[strings.ToLower(member.Username)] = struct{}{}
	}
	invalid := make([]string, 0)
	for _, username := range requestedUsernames {
		if username == strings.ToLower(user.Username) {
			invalid = append(invalid, username)
			continue
		}
		if _, exists := found[username]; !exists {
			invalid = append(invalid, username)
		}
	}
	if len(requestedUsernames) == 0 || len(invalid) > 0 {
		message := "Enter at least one valid username"
		if len(invalid) > 0 {
			message = "Unknown, duplicate, or unavailable usernames: " + strings.Join(invalid, ", ")
		}
		errFields := map[string]string{"usernames_to_add": message}
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid Entry", errFields))
	}

	chat := chatManager.CreateGroup(db, *user, usersToAdd, data)
	if chat.ID == nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create group chat"))
	}
	response := schemas.GroupChatInputResponseSchema{
		ResponseSchema: middleware.OKResponse("Chat created"),
		Data:           chat.Init(),
	}
	return c.Status(201).JSON(response)
}

func (endpoint Endpoint) LeaveGroupChat(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	chatID, errData := utils.ParseUUID(c.Params("chat_id"))
	if errData != nil {
		return c.Status(400).JSON(errData)
	}

	chat := chatManager.GetByID(db, *chatID)
	if chat.ID == nil || chat.Ctype != choices.CGROUP {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Group chat does not exist"))
	}
	if chat.OwnerID.String() == user.ID.String() {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_NOT_ALLOWED, "The owner must delete the group instead of leaving it"))
	}
	if !chatManager.UserIsMember(chat, *user) {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "You are not a member of this group"))
	}
	ctx, cancel := db.Context()
	defer cancel()
	result, err := db.Collection(database.Chats).UpdateOne(ctx, bson.M{"_id": chat.ID, "user_ids": user.ID}, bson.M{"$pull": bson.M{"user_ids": user.ID}, "$set": bson.M{"updated_at": time.Now().UTC()}})
	if err != nil || result.ModifiedCount == 0 {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to leave group"))
	}
	return c.Status(200).JSON(middleware.OKResponse("Left group chat"))
}
