package routes

import (
	"log"
	"mime/multipart"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func formFiles(form *multipart.Form) []*multipart.FileHeader {
	files := append([]*multipart.FileHeader{}, form.File["files"]...)
	return append(files, form.File["files[]"]...)
}

func formRemovalIDs(values map[string][]string) map[string]struct{} {
	result := map[string]struct{}{}
	all := append([]string{}, values["remove_attachment_ids"]...)
	all = append(all, values["remove_attachment_ids[]"]...)
	for _, value := range all {
		for _, id := range strings.Split(value, ",") {
			id = strings.TrimSpace(id)
			if id != "" {
				result[id] = struct{}{}
			}
		}
	}
	return result
}

func splitAttachments(existing []models.Attachment, removed map[string]struct{}) (kept, deleted []models.Attachment) {
	for _, item := range existing {
		if _, ok := removed[item.ID]; ok {
			deleted = append(deleted, item)
		} else {
			kept = append(kept, item)
		}
	}
	return kept, deleted
}

func (endpoint Endpoint) UpdateQuestion(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	ctx, cancel := db.FileContext()
	defer cancel()

	var question models.Question
	if db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	if question.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can edit this question"))
	}
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data when editing a question"))
	}

	title := cleanText(formValue(form.Value, "title"))
	body := cleanText(formValue(form.Value, "body"))
	if title == "" {
		title = question.Title
	}
	if body == "" {
		body = question.Body
	}
	tags := formTags(form.Value)
	if len(tags) == 0 {
		tags = question.Tags
	}
	if errData := validateQuestionInput(title, body, tags); errData != nil {
		return c.Status(422).JSON(errData)
	}

	kept, removed := splitAttachments(question.Attachments, formRemovalIDs(form.Value))
	newFiles, saveErr := storage.SaveFiles(ctx, db, user.ID, "question", formFiles(form), questionMaxFiles-len(kept), storage.DefaultMaxFileBytes)
	if saveErr != nil {
		return attachmentUploadError(c, saveErr, "")
	}
	attachments := append(kept, newFiles...)
	if len(attachments) > questionMaxFiles {
		if err := storage.DeleteAttachments(ctx, db, newFiles); err != nil {
			log.Printf("cleanup rejected question attachments: %v", err)
		}
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "A question can have at most 10 attachments"))
	}

	now := time.Now().UTC()
	question.Title = title
	question.Body = body
	question.Tags = tags
	question.Attachments = attachments
	question.UpdatedAt = now
	question.LastActivityAt = now
	if err := db.UpdateByID(ctx, database.Questions, question.ID, bson.M{"$set": bson.M{
		"title": title, "body": body, "tags": tags, "attachments": attachments,
		"updated_at": now, "last_activity_at": now,
	}}); err != nil {
		if cleanupErr := storage.DeleteAttachments(ctx, db, newFiles); cleanupErr != nil {
			log.Printf("cleanup question attachments after update failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question"))
	}
	if err := storage.DeleteAttachments(ctx, db, removed); err != nil {
		log.Printf("delete removed question attachments: %v", err)
	}
	invalidateForumTagCache()
	question.AuthorObj = *user
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Question updated", "data": question.Init()})
}

func (endpoint Endpoint) UpdateAnswer(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}
	ctx, cancel := db.FileContext()
	defer cancel()
	var answer models.Answer
	if db.FindOne(ctx, database.Answers, bson.M{"_id": answerID}, &answer) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer not found"))
	}
	if answer.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can edit this answer"))
	}
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data when editing an answer"))
	}
	body := cleanText(formValue(form.Value, "body"))
	if body == "" {
		body = answer.Body
	}
	if errData := validateAnswerBody(body); errData != nil {
		return c.Status(422).JSON(errData)
	}
	kept, removed := splitAttachments(answer.Attachments, formRemovalIDs(form.Value))
	newFiles, saveErr := storage.SaveFiles(ctx, db, user.ID, "answer", formFiles(form), answerMaxFiles-len(kept), storage.DefaultMaxFileBytes)
	if saveErr != nil {
		return attachmentUploadError(c, saveErr, "")
	}
	attachments := append(kept, newFiles...)
	if len(attachments) > answerMaxFiles {
		if err := storage.DeleteAttachments(ctx, db, newFiles); err != nil {
			log.Printf("cleanup rejected answer attachments: %v", err)
		}
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "An answer can have at most 10 attachments"))
	}
	previousBody := answer.Body
	previousAttachments := append([]models.Attachment(nil), answer.Attachments...)
	previousUpdatedAt := answer.UpdatedAt
	now := time.Now().UTC()
	answer.Body = body
	answer.Attachments = attachments
	answer.UpdatedAt = now
	if err := db.UpdateByID(ctx, database.Answers, answer.ID, bson.M{"$set": bson.M{
		"body": body, "attachments": attachments, "updated_at": now,
	}}); err != nil {
		if cleanupErr := storage.DeleteAttachments(ctx, db, newFiles); cleanupErr != nil {
			log.Printf("cleanup answer attachments after update failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update answer"))
	}
	if err := db.UpdateByID(ctx, database.Questions, answer.QuestionID, bson.M{"$set": bson.M{"last_activity_at": now, "updated_at": now}}); err != nil {
		if rollbackErr := db.UpdateByID(ctx, database.Answers, answer.ID, bson.M{"$set": bson.M{
			"body": previousBody, "attachments": previousAttachments, "updated_at": previousUpdatedAt,
		}}); rollbackErr != nil {
			log.Printf("rollback answer %s after question activity failure: %v", answer.ID.String(), rollbackErr)
		}
		if cleanupErr := storage.DeleteAttachments(ctx, db, newFiles); cleanupErr != nil {
			log.Printf("cleanup answer attachments after activity failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question activity"))
	}
	if err := storage.DeleteAttachments(ctx, db, removed); err != nil {
		log.Printf("delete removed answer attachments: %v", err)
	}
	answer.AuthorObj = *user
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Answer updated", "data": answer.Init()})
}
