package routes

import (
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/handlers"
	messenger "github.com/jmaaarcus/forum/internal/message"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/models/choices"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const messageMaxFiles = 10

func resolveForumMessageChat(db *database.DB, user *models.User, chatIDRaw, username string) (models.Chat, *utils.ErrorResponse) {
	if strings.TrimSpace(chatIDRaw) != "" {
		chatID := uuid.Parse(strings.TrimSpace(chatIDRaw))
		if chatID == nil {
			err := utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid chat ID")
			return models.Chat{}, &err
		}
		chat := chatManager.GetSingleUserChat(db, *user, chatID)
		if chat.ID == nil {
			err := utils.RequestErr(utils.ERR_NON_EXISTENT, "User has no chat with that ID")
			return models.Chat{}, &err
		}
		return chat, nil
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" {
		err := utils.RequestErr(utils.ERR_INVALID_ENTRY, "Provide chat_id or username")
		return models.Chat{}, &err
	}
	ctx, cancel := db.Context()
	recipient, findErr := handlers.FindUserByUsername(ctx, db, username)
	cancel()
	if findErr != nil || recipient.ID == nil {
		err := utils.RequestErr(utils.ERR_INVALID_ENTRY, "No user with that username")
		return models.Chat{}, &err
	}
	if recipient.ID.String() == user.ID.String() {
		err := utils.RequestErr(utils.ERR_INVALID_ENTRY, "You cannot message yourself")
		return models.Chat{}, &err
	}
	chat := chatManager.GetDMChat(db, *user, recipient)
	if chat.ID == nil {
		created, createErr := chatManager.Create(db, *user, choices.CDM, []models.User{recipient})
		if createErr != nil {
			chat = chatManager.GetDMChat(db, *user, recipient)
			if chat.ID == nil {
				err := utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create chat")
				return models.Chat{}, &err
			}
		} else {
			chat = created
		}
	}
	return chat, nil
}

// SendMessageWithAttachments accepts multipart/form-data. It keeps the legacy
// JSON message route intact while adding multiple GridFS-backed attachments.
func (endpoint Endpoint) SendMessageWithAttachments(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data for file messages"))
	}
	chatIDRaw := formValue(form.Value, "chat_id")
	username := formValue(form.Value, "username")
	text := cleanText(formValue(form.Value, "text"))
	files := append(form.File["files"], form.File["files[]"]...)
	if text == "" && len(files) == 0 {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "A message needs text or at least one file"))
	}
	if len([]rune(text)) > 100000 {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Message text is too long"))
	}
	chat, errData := resolveForumMessageChat(db, user, chatIDRaw, username)
	if errData != nil {
		status := 422
		switch errData.Code {
		case utils.ERR_NON_EXISTENT:
			status = 404
		case utils.ERR_SERVER_ERROR:
			status = 500
		}
		return c.Status(status).JSON(errData)
	}
	ctx, cancel := db.FileContext()
	defer cancel()
	attachments, saveErr := storage.SaveFiles(ctx, db, user.ID, "message", files, messageMaxFiles, storage.DefaultMaxFileBytes)
	if saveErr != nil {
		return attachmentUploadError(c, saveErr, "")
	}
	var textPtr *string
	if text != "" {
		textPtr = &text
	}
	message := models.Message{BaseModel: models.NewBaseModel(), SenderID: user.ID, SenderObj: *user, ChatID: chat.ID, ChatObj: chat, Text: textPtr, Attachments: attachments}
	if err := db.Insert(ctx, database.Messages, &message); err != nil {
		if cleanupErr := storage.DeleteAttachments(ctx, db, attachments); cleanupErr != nil {
			log.Printf("cleanup message attachments after insert failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to send message"))
	}
	if err := db.UpdateByID(ctx, database.Chats, chat.ID, bson.M{"$set": bson.M{"updated_at": message.CreatedAt}}); err != nil {
		if rollbackErr := db.DeleteByID(ctx, database.Messages, message.ID); rollbackErr != nil {
			log.Printf("rollback message %s after chat activity failure: %v", message.ID.String(), rollbackErr)
		}
		if cleanupErr := storage.DeleteAttachments(ctx, db, attachments); cleanupErr != nil {
			log.Printf("cleanup message attachments after activity failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update chat activity"))
	}
	messenger.BroadcastMessageCreated(message)
	return c.Status(201).JSON(fiber.Map{"status": "success", "message": "Message sent", "data": message.Init()})
}
