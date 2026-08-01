package message

import (
	"encoding/json"
	"log"

	"github.com/gofiber/contrib/websocket"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/handlers"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
)

var chatManager = handlers.ChatManager{}

type socketMessageEvent struct {
	Status string    `json:"status"`
	ID     uuid.UUID `json:"id"`
}

type socketMessagePayload struct {
	models.Message
	Status string `json:"status"`
}

func ValidateChatMembership(c *websocket.Conn, db *database.DB, user models.User, id string) (*int, *string, *string) {
	chatID, parseErr := utils.ParseUUID(id)
	if parseErr != nil || chatID == nil {
		errCode, errType, errMsg := 4004, "invalid_input", "Invalid chat ID"
		return &errCode, &errType, &errMsg
	}
	chat := chatManager.GetByID(db, *chatID)
	if chat.ID == nil {
		errCode, errType, errMsg := 4004, utils.ERR_NON_EXISTENT, "Chat not found"
		return &errCode, &errType, &errMsg
	}
	if user.ID.String() != chat.OwnerID.String() && !chatManager.UserIsMember(chat, user) {
		errCode, errType, errMsg := 4001, "invalid_member", "You're not a member of this chat"
		return &errCode, &errType, &errMsg
	}
	c.Locals("chatID", chat.ID)
	return nil, nil, nil
}

func AddChatClient(c *websocket.Conn, db *database.DB, id string) (*int, *string, *string) {
	user, _ := c.Locals("user").(*models.User)
	if user == nil {
		errCode, errType, errMsg := 4001, utils.ERR_UNAUTHORIZED_USER, "Unauthorized user"
		return &errCode, &errType, &errMsg
	}
	if errCode, errType, errMsg := ValidateChatMembership(c, db, *user, id); errCode != nil {
		return errCode, errType, errMsg
	}
	c.Locals("socketType", "chat")
	AddClient(c)
	return nil, nil, nil
}

func broadcastChatMessage(groupName string, data []byte) {
	for _, client := range SnapshotClients("chat") {
		if client.Locals("groupName") != groupName {
			continue
		}
		user, userOK := client.Locals("user").(*models.User)
		if !userOK || user == nil {
			continue
		}
		err := writeMessage(client, websocket.TextMessage, data)
		if err != nil {
			log.Println("websocket write:", err)
		}
	}
}

func BroadcastMessageCreated(message models.Message) {
	payload, err := json.Marshal(socketMessagePayload{Message: message.Init(), Status: "CREATED"})
	if err == nil {
		broadcastChatMessage("chat_"+message.ChatID.String(), payload)
	}
}

func BroadcastMessageUpdated(message models.Message) {
	payload, err := json.Marshal(socketMessagePayload{Message: message.Init(), Status: "UPDATED"})
	if err == nil {
		broadcastChatMessage("chat_"+message.ChatID.String(), payload)
	}
}

func BroadcastMessageDeletion(chatID, messageID uuid.UUID) {
	payload, err := json.Marshal(socketMessageEvent{Status: "DELETED", ID: messageID})
	if err == nil {
		broadcastChatMessage("chat_"+chatID.String(), payload)
	}
}

func ChatSocket(c *websocket.Conn, db *database.DB) {
	user, _ := c.Locals("websocketUser").(*models.User)
	if user == nil {
		token := c.Headers("Authorization")
		if token == "" {
			token, _ = c.Locals("websocketAuthorization").(string)
		}
		var errMessage *string
		user, errMessage = ValidateAuth(db, token)
		if errMessage != nil {
			ReturnError(c, utils.ERR_INVALID_TOKEN, *errMessage, 4001)
			return
		}
	}
	c.Locals("user", user)
	chatID := c.Params("id")
	if errCode, errType, errMsg := AddChatClient(c, db, chatID); errCode != nil {
		ReturnError(c, *errType, *errMsg, *errCode)
		return
	}
	canonicalChatID, _ := c.Locals("chatID").(uuid.UUID)
	c.Locals("groupName", "chat_"+canonicalChatID.String())
	defer RemoveClient(c)
	c.SetReadLimit(1024)

	// Message mutations are performed through authenticated HTTP endpoints.
	// The socket is deliberately receive-only so clients cannot forge or replay
	// chat events. Reading here only keeps the connection alive until closure.
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
		ReturnError(c, "read_only_socket", "Send and edit messages through the HTTP API", 4003)
	}
}
