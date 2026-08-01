package routes

import (
	"context"
	"fmt"
	"log"
	"mime/multipart"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/handlers"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type forumProfileStats struct {
	QuestionsAsked  int64 `json:"questions_asked"`
	AnswersPosted   int64 `json:"answers_posted"`
	AcceptedAnswers int64 `json:"accepted_answers"`
}

type profileAnswerItem struct {
	models.Answer
	QuestionTitle string `json:"question_title"`
	QuestionSlug  string `json:"question_slug"`
}

type profileForumData struct {
	schemas.PaginatedResponseDataSchema
	Profile   models.User         `json:"profile"`
	Stats     forumProfileStats   `json:"stats"`
	Tab       string              `json:"tab"`
	Questions []models.Question   `json:"questions"`
	Answers   []profileAnswerItem `json:"answers"`
}

func profileStats(ctx context.Context, db *database.DB, user models.User) (forumProfileStats, error) {
	type result struct {
		name  string
		value int64
		err   error
	}
	results := make(chan result, 3)
	go func() {
		value, err := db.Collection(database.Questions).CountDocuments(ctx, bson.M{"author_id": user.ID})
		results <- result{name: "questions", value: value, err: err}
	}()
	go func() {
		value, err := db.Collection(database.Answers).CountDocuments(ctx, bson.M{"author_id": user.ID})
		results <- result{name: "answers", value: value, err: err}
	}()
	go func() {
		value, err := db.Collection(database.Answers).CountDocuments(ctx, bson.M{"author_id": user.ID, "is_accepted": true})
		results <- result{name: "accepted", value: value, err: err}
	}()

	var stats forumProfileStats
	for range 3 {
		item := <-results
		if item.err != nil {
			return stats, fmt.Errorf("count profile %s: %w", item.name, item.err)
		}
		switch item.name {
		case "questions":
			stats.QuestionsAsked = item.value
		case "answers":
			stats.AnswersPosted = item.value
		case "accepted":
			stats.AcceptedAnswers = item.value
		}
	}
	return stats, nil
}

func (endpoint Endpoint) RetrieveForumProfile(c *fiber.Ctx) error {
	db := endpoint.DB
	viewer := middleware.RequestUser(c)
	username := strings.ToLower(strings.TrimSpace(c.Params("username")))
	ctx, cancel := db.Context()
	profile, err := handlers.FindUserByUsername(ctx, db, username)
	if err != nil || profile.ID == nil {
		cancel()
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "No user with that username"))
	}
	stats, statsErr := profileStats(ctx, db, profile)
	cancel()
	if statsErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load profile statistics"))
	}

	tab := strings.ToLower(strings.TrimSpace(c.Query("tab", "questions")))
	if tab != "questions" && tab != "answers" && tab != "accepted" {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "tab must be questions, answers, or accepted"))
	}
	data := profileForumData{Profile: profile.Init(), Stats: stats, Tab: tab, Questions: []models.Question{}, Answers: []profileAnswerItem{}}
	if tab == "questions" {
		questions := []models.Question{}
		query := &paginator.MongoQuery{
			Collection: db.Collection(database.Questions),
			Filter:     bson.M{"author_id": profile.ID},
			Options:    options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetProjection(questionListProjection),
			After: func(ctx context.Context, destination any) error {
				return hydrateQuestionsBatch(ctx, db, *destination.(*[]models.Question), viewer)
			},
		}
		page, pageErr := paginator.PaginateDB(query, c, &questions, paginator.Options{DefaultPageSize: 10, MaxPageSize: 50})
		if pageErr != nil {
			return c.Status(paginator.ErrorStatus(pageErr)).JSON(pageErr)
		}
		data.PaginatedResponseDataSchema = *page
		data.Questions = questions
		return c.JSON(fiber.Map{"status": "success", "message": "Profile questions fetched", "data": data})
	}

	filter := bson.M{"author_id": profile.ID}
	if tab == "accepted" {
		filter["is_accepted"] = true
	}
	answers := []models.Answer{}
	query := &paginator.MongoQuery{
		Collection: db.Collection(database.Answers),
		Filter:     filter,
		Options:    options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}),
		After: func(ctx context.Context, destination any) error {
			return hydrateAnswersBatch(ctx, db, *destination.(*[]models.Answer), viewer)
		},
	}
	page, pageErr := paginator.PaginateDB(query, c, &answers, paginator.Options{DefaultPageSize: 10, MaxPageSize: 50})
	if pageErr != nil {
		return c.Status(paginator.ErrorStatus(pageErr)).JSON(pageErr)
	}
	ctx, cancel = db.Context()
	questionIDs := make([]uuid.UUID, 0, len(answers))
	for _, answer := range answers {
		questionIDs = append(questionIDs, answer.QuestionID)
	}
	questionByID := make(map[string]models.Question, len(questionIDs))
	if len(questionIDs) > 0 {
		cursor, findErr := db.Collection(database.Questions).Find(ctx, bson.M{"_id": bson.M{"$in": questionIDs}}, options.Find().SetProjection(bson.M{"title": 1, "slug": 1}))
		if findErr == nil {
			var questions []models.Question
			if cursor.All(ctx, &questions) == nil {
				for _, question := range questions {
					questionByID[question.ID.String()] = question
				}
			}
			_ = cursor.Close(ctx)
		}
	}
	items := make([]profileAnswerItem, 0, len(answers))
	for _, answer := range answers {
		if question, ok := questionByID[answer.QuestionID.String()]; ok {
			items = append(items, profileAnswerItem{Answer: answer, QuestionTitle: question.Title, QuestionSlug: question.Slug})
		}
	}
	cancel()
	data.PaginatedResponseDataSchema = *page
	data.Answers = items
	return c.JSON(fiber.Map{"status": "success", "message": "Profile answers fetched", "data": data})
}

func firstFile(files map[string][]*multipart.FileHeader, key string) *multipart.FileHeader {
	if rows := files[key]; len(rows) > 0 {
		return rows[0]
	}
	return nil
}

func saveProfileImage(ctx context.Context, db *database.DB, user models.User, header *multipart.FileHeader, purpose string) (*models.Attachment, error) {
	if header == nil {
		return nil, nil
	}
	rows, err := storage.SaveFiles(ctx, db, user.ID, purpose, []*multipart.FileHeader{header}, 1, storage.DefaultMaxFileBytes)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 || !rows[0].IsImage() {
		if cleanupErr := storage.DeleteAttachments(ctx, db, rows); cleanupErr != nil {
			log.Printf("cleanup invalid profile image: %v", cleanupErr)
		}
		return nil, storage.ErrInvalidFile
	}
	return &rows[0], nil
}

func (endpoint Endpoint) UpdateProfileMedia(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data for profile media"))
	}
	avatarHeader := firstFile(form.File, "avatar")
	coverHeader := firstFile(form.File, "cover")
	removeAvatar := strings.EqualFold(formValue(form.Value, "remove_avatar"), "true")
	removeCover := strings.EqualFold(formValue(form.Value, "remove_cover"), "true")
	if avatarHeader == nil && coverHeader == nil && !removeAvatar && !removeCover {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Choose an avatar or cover image"))
	}

	ctx, cancel := db.FileContext()
	defer cancel()
	newAvatar, avatarErr := saveProfileImage(ctx, db, *user, avatarHeader, "profile-avatar")
	if avatarErr != nil {
		return attachmentUploadError(c, avatarErr, "Avatar must be a JPG, PNG, GIF, or WebP image up to 20 MB")
	}
	newCover, coverErr := saveProfileImage(ctx, db, *user, coverHeader, "profile-cover")
	if coverErr != nil {
		if newAvatar != nil {
			if cleanupErr := storage.DeleteAttachments(ctx, db, []models.Attachment{*newAvatar}); cleanupErr != nil {
				log.Printf("cleanup avatar after cover upload failure: %v", cleanupErr)
			}
		}
		return attachmentUploadError(c, coverErr, "Cover must be a JPG, PNG, GIF, or WebP image up to 20 MB")
	}
	oldAvatar, oldCover := user.ProfileAvatar, user.ProfileCover
	if newAvatar != nil {
		user.ProfileAvatar = newAvatar
	} else if removeAvatar {
		user.ProfileAvatar = nil
	}
	if newCover != nil {
		user.ProfileCover = newCover
	} else if removeCover {
		user.ProfileCover = nil
	}
	user.UpdatedAt = time.Now().UTC()
	setFields := bson.M{"updated_at": user.UpdatedAt}
	unsetFields := bson.M{}
	if newAvatar != nil {
		setFields["profile_avatar"] = newAvatar
	} else if removeAvatar {
		unsetFields["profile_avatar"] = ""
	}
	if newCover != nil {
		setFields["profile_cover"] = newCover
	} else if removeCover {
		unsetFields["profile_cover"] = ""
	}
	update := bson.M{"$set": setFields}
	if len(unsetFields) > 0 {
		update["$unset"] = unsetFields
	}
	if err := db.UpdateByID(ctx, database.Users, user.ID, update); err != nil {
		if newAvatar != nil {
			if cleanupErr := storage.DeleteAttachments(ctx, db, []models.Attachment{*newAvatar}); cleanupErr != nil {
				log.Printf("cleanup avatar after profile update failure: %v", cleanupErr)
			}
		}
		if newCover != nil {
			if cleanupErr := storage.DeleteAttachments(ctx, db, []models.Attachment{*newCover}); cleanupErr != nil {
				log.Printf("cleanup cover after profile update failure: %v", cleanupErr)
			}
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update profile media"))
	}
	if oldAvatar != nil && (newAvatar != nil || removeAvatar) {
		if cleanupErr := storage.DeleteAttachments(ctx, db, []models.Attachment{*oldAvatar}); cleanupErr != nil {
			log.Printf("delete previous profile avatar: %v", cleanupErr)
		}
	}
	if oldCover != nil && (newCover != nil || removeCover) {
		if cleanupErr := storage.DeleteAttachments(ctx, db, []models.Attachment{*oldCover}); cleanupErr != nil {
			log.Printf("delete previous profile cover: %v", cleanupErr)
		}
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Profile media updated", "data": user.InitPrivate()})
}
