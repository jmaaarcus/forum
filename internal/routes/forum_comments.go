package routes

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type forumCommentInput struct {
	Body string `json:"body" validate:"required,min=2,max=2000"`
}

type forumCommentListData struct {
	schemas.PaginatedResponseDataSchema
	Comments []models.ForumComment `json:"comments"`
}

func hydrateForumComment(ctx context.Context, db *database.DB, comment *models.ForumComment) error {
	author, err := forumUser(ctx, db, comment.AuthorID)
	if err != nil {
		return err
	}
	comment.AuthorObj = author
	if comment.ReplyToID != nil {
		replyTo, replyErr := forumUser(ctx, db, *comment.ReplyToID)
		if replyErr == nil {
			comment.ReplyToObj = &replyTo
		}
	}
	return nil
}

func commentQuery(db *database.DB, filter bson.M) *paginator.MongoQuery {
	return &paginator.MongoQuery{
		Collection: db.Collection(database.ForumComments),
		Filter:     filter,
		Options:    options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}),
		After: func(ctx context.Context, destination any) error {
			return hydrateForumCommentsBatch(ctx, db, *destination.(*[]models.ForumComment))
		},
	}
}

func (endpoint Endpoint) RetrieveQuestionComments(c *fiber.Ctx) error {
	ctx, cancel := endpoint.DB.Context()
	var question models.Question
	err := endpoint.DB.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question)
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	comments := []models.ForumComment{}
	page, pageErr := paginator.PaginateDB(commentQuery(endpoint.DB, bson.M{"question_id": question.ID}), c, &comments, paginator.Options{DefaultPageSize: 50, MaxPageSize: 200})
	if pageErr != nil {
		return c.Status(paginator.ErrorStatus(pageErr)).JSON(pageErr)
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Comments fetched", "data": forumCommentListData{PaginatedResponseDataSchema: *page, Comments: comments}})
}

func (endpoint Endpoint) RetrieveAnswerComments(c *fiber.Ctx) error {
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}
	ctx, cancel := endpoint.DB.Context()
	var answer models.Answer
	err := endpoint.DB.FindOne(ctx, database.Answers, bson.M{"_id": answerID}, &answer)
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer not found"))
	}
	comments := []models.ForumComment{}
	page, pageErr := paginator.PaginateDB(commentQuery(endpoint.DB, bson.M{"answer_id": answer.ID}), c, &comments, paginator.Options{DefaultPageSize: 50, MaxPageSize: 200})
	if pageErr != nil {
		return c.Status(paginator.ErrorStatus(pageErr)).JSON(pageErr)
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Comments fetched", "data": forumCommentListData{PaginatedResponseDataSchema: *page, Comments: comments}})
}

func (endpoint Endpoint) createForumComment(c *fiber.Ctx, questionID *uuid.UUID, answerID *uuid.UUID, parent *models.ForumComment) error {
	user := middleware.RequestUser(c)
	data := forumCommentInput{}
	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}
	body := cleanText(data.Body)
	if len([]rune(body)) < 2 || len([]rune(body)) > 2000 {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Comment must contain 2 to 2000 characters"))
	}
	comment := models.ForumComment{BaseModel: models.NewBaseModel(), QuestionID: questionID, AnswerID: answerID, AuthorID: user.ID, AuthorObj: *user, Body: body}
	if parent != nil {
		comment.ParentID = &parent.ID
		comment.ReplyToID = &parent.AuthorID
		comment.AncestorIDs = append(append([]uuid.UUID{}, parent.AncestorIDs...), parent.ID)
	}
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	if err := endpoint.DB.Insert(ctx, database.ForumComments, &comment); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to post comment"))
	}
	rollbackComment := func() {
		if err := endpoint.DB.DeleteByID(ctx, database.ForumComments, comment.ID); err != nil {
			log.Printf("rollback forum comment %s: %v", comment.ID.String(), err)
		}
	}
	now := comment.CreatedAt
	if answerID != nil {
		if err := endpoint.DB.UpdateByID(ctx, database.Answers, *answerID, bson.M{"$inc": bson.M{"comment_count": 1}, "$set": bson.M{"updated_at": now}}); err != nil {
			rollbackComment()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update answer comment count"))
		}
		var answer models.Answer
		if err := endpoint.DB.FindOne(ctx, database.Answers, bson.M{"_id": *answerID}, &answer); err != nil {
			if _, rollbackErr := endpoint.DB.Collection(database.Answers).UpdateByID(ctx, *answerID, bson.M{"$inc": bson.M{"comment_count": -1}}); rollbackErr != nil {
				log.Printf("rollback answer %s comment count: %v", answerID.String(), rollbackErr)
			}
			rollbackComment()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load answer question"))
		}
		if err := endpoint.DB.UpdateByID(ctx, database.Questions, answer.QuestionID, bson.M{"$set": bson.M{"last_activity_at": now, "updated_at": now}}); err != nil {
			if _, rollbackErr := endpoint.DB.Collection(database.Answers).UpdateByID(ctx, *answerID, bson.M{"$inc": bson.M{"comment_count": -1}}); rollbackErr != nil {
				log.Printf("rollback answer %s comment count: %v", answerID.String(), rollbackErr)
			}
			rollbackComment()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question activity"))
		}
	} else if questionID != nil {
		if err := endpoint.DB.UpdateByID(ctx, database.Questions, *questionID, bson.M{"$inc": bson.M{"comment_count": 1}, "$set": bson.M{"last_activity_at": now, "updated_at": now}}); err != nil {
			rollbackComment()
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question comment count"))
		}
	}
	if parent != nil {
		replyTo := parent.AuthorObj
		if replyTo.ID == nil {
			replyTo, _ = forumUser(ctx, endpoint.DB, parent.AuthorID)
		}
		comment.ReplyToObj = &replyTo
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "message": "Comment posted", "data": comment.Init()})
}

func (endpoint Endpoint) CreateQuestionComment(c *fiber.Ctx) error {
	ctx, cancel := endpoint.DB.Context()
	var question models.Question
	err := endpoint.DB.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question)
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	return endpoint.createForumComment(c, &question.ID, nil, nil)
}

func (endpoint Endpoint) CreateAnswerComment(c *fiber.Ctx) error {
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}
	ctx, cancel := endpoint.DB.Context()
	var answer models.Answer
	err := endpoint.DB.FindOne(ctx, database.Answers, bson.M{"_id": answerID}, &answer)
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer not found"))
	}
	return endpoint.createForumComment(c, nil, &answer.ID, nil)
}

func (endpoint Endpoint) ReplyToForumComment(c *fiber.Ctx) error {
	commentID := uuid.Parse(c.Params("comment_id"))
	if commentID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid comment ID"))
	}
	ctx, cancel := endpoint.DB.Context()
	var parent models.ForumComment
	err := endpoint.DB.FindOne(ctx, database.ForumComments, bson.M{"_id": commentID}, &parent)
	if err == nil {
		_ = hydrateForumComment(ctx, endpoint.DB, &parent)
	}
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Comment not found"))
	}
	return endpoint.createForumComment(c, parent.QuestionID, parent.AnswerID, &parent)
}

func (endpoint Endpoint) UpdateForumComment(c *fiber.Ctx) error {
	commentID := uuid.Parse(c.Params("comment_id"))
	if commentID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid comment ID"))
	}
	user := middleware.RequestUser(c)
	data := forumCommentInput{}
	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}
	body := strings.TrimSpace(data.Body)
	if len([]rune(body)) < 2 || len([]rune(body)) > 2000 {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Comment must contain 2 to 2000 characters"))
	}
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	var comment models.ForumComment
	if endpoint.DB.FindOne(ctx, database.ForumComments, bson.M{"_id": commentID}, &comment) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Comment not found"))
	}
	if comment.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can edit this comment"))
	}
	now := time.Now().UTC()
	comment.Body = body
	comment.UpdatedAt = now
	if err := endpoint.DB.UpdateByID(ctx, database.ForumComments, comment.ID, bson.M{"$set": bson.M{"body": body, "updated_at": now}}); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update comment"))
	}
	comment.AuthorObj = *user
	if comment.ReplyToID != nil {
		replyTo, _ := forumUser(ctx, endpoint.DB, *comment.ReplyToID)
		comment.ReplyToObj = &replyTo
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Comment updated", "data": comment.Init()})
}

func descendantCommentIDs(ctx context.Context, db *database.DB, root uuid.UUID) ([]uuid.UUID, error) {
	// New comments persist every ancestor ID, allowing a single indexed query
	// regardless of reply depth. The parent_id traversal remains as a fallback
	// for comments created before ancestor_ids was introduced.
	cursor, err := db.Collection(database.ForumComments).Find(
		ctx,
		bson.M{"$or": bson.A{bson.M{"_id": root}, bson.M{"ancestor_ids": root}}},
		options.Find().SetProjection(bson.M{"_id": 1}),
	)
	if err == nil {
		var indexed []models.ForumComment
		decodeErr := cursor.All(ctx, &indexed)
		_ = cursor.Close(ctx)
		if decodeErr != nil {
			return nil, decodeErr
		}
		if len(indexed) > 1 {
			ids := make([]uuid.UUID, 0, len(indexed))
			for _, item := range indexed {
				ids = append(ids, item.ID)
			}
			return ids, nil
		}
	}

	all := []uuid.UUID{root}
	frontier := []uuid.UUID{root}
	for len(frontier) > 0 {
		cursor, findErr := db.Collection(database.ForumComments).Find(ctx, bson.M{"parent_id": bson.M{"$in": frontier}}, options.Find().SetProjection(bson.M{"_id": 1}))
		if findErr != nil {
			return nil, findErr
		}
		var children []models.ForumComment
		decodeErr := cursor.All(ctx, &children)
		_ = cursor.Close(ctx)
		if decodeErr != nil {
			return nil, decodeErr
		}
		frontier = frontier[:0]
		for _, child := range children {
			all = append(all, child.ID)
			frontier = append(frontier, child.ID)
		}
	}
	return all, nil
}

func (endpoint Endpoint) DeleteForumComment(c *fiber.Ctx) error {
	commentID := uuid.Parse(c.Params("comment_id"))
	if commentID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid comment ID"))
	}
	user := middleware.RequestUser(c)
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	var comment models.ForumComment
	if endpoint.DB.FindOne(ctx, database.ForumComments, bson.M{"_id": commentID}, &comment) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Comment not found"))
	}
	if comment.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can delete this comment"))
	}
	ids, err := descendantCommentIDs(ctx, endpoint.DB, comment.ID)
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to resolve comment replies"))
	}
	if err := endpoint.DB.DeleteMany(ctx, database.ForumComments, bson.M{"_id": bson.M{"$in": ids}}); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete comment"))
	}
	if comment.AnswerID != nil {
		count, countErr := endpoint.DB.Collection(database.ForumComments).CountDocuments(ctx, bson.M{"answer_id": *comment.AnswerID})
		if countErr != nil || endpoint.DB.UpdateByID(ctx, database.Answers, *comment.AnswerID, bson.M{"$set": bson.M{"comment_count": count}}) != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Comment deleted, but answer count could not be synchronized"))
		}
	} else if comment.QuestionID != nil {
		count, countErr := endpoint.DB.Collection(database.ForumComments).CountDocuments(ctx, bson.M{"question_id": *comment.QuestionID})
		if countErr != nil || endpoint.DB.UpdateByID(ctx, database.Questions, *comment.QuestionID, bson.M{"$set": bson.M{"comment_count": count}}) != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Comment deleted, but question count could not be synchronized"))
		}
	}
	return c.JSON(fiber.Map{
		"status":  "success",
		"message": "Comment deleted",
		"data":    fiber.Map{"deleted_count": len(ids)},
	})
}
