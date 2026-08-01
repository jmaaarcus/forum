package routes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/models/choices"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func deleteChatCascade(ctx context.Context, db *database.DB, chat models.Chat) error {
	cursor, err := db.Collection(database.Messages).Find(ctx, bson.M{"chat_id": chat.ID})
	if err != nil {
		return fmt.Errorf("list chat messages: %w", err)
	}
	var messages []models.Message
	if err := cursor.All(ctx, &messages); err != nil {
		_ = cursor.Close(ctx)
		return fmt.Errorf("decode chat messages: %w", err)
	}
	_ = cursor.Close(ctx)

	if err := db.DeleteMany(ctx, database.Messages, bson.M{"chat_id": chat.ID}); err != nil {
		return fmt.Errorf("delete chat messages: %w", err)
	}
	if err := db.DeleteByID(ctx, database.Chats, chat.ID); err != nil {
		return fmt.Errorf("delete chat: %w", err)
	}

	var attachmentErr error
	for _, message := range messages {
		attachmentErr = errors.Join(attachmentErr, storage.DeleteAttachments(ctx, db, message.Attachments))
	}
	if attachmentErr != nil {
		return fmt.Errorf("delete chat attachments: %w", attachmentErr)
	}
	return nil
}

func deleteForumAnswerCascade(ctx context.Context, db *database.DB, answer models.Answer) error {
	if err := db.DeleteMany(ctx, database.ForumComments, bson.M{"answer_id": answer.ID}); err != nil {
		return fmt.Errorf("delete answer comments: %w", err)
	}
	if err := db.DeleteMany(ctx, database.ForumVotes, bson.M{"target_key": forumTargetKey("ANSWER", answer.ID)}); err != nil {
		return fmt.Errorf("delete answer votes: %w", err)
	}
	if err := db.DeleteByID(ctx, database.Answers, answer.ID); err != nil {
		return fmt.Errorf("delete answer: %w", err)
	}

	answerCount, err := db.Collection(database.Answers).CountDocuments(ctx, bson.M{"question_id": answer.QuestionID})
	if err != nil {
		return fmt.Errorf("recount question answers: %w", err)
	}
	now := time.Now().UTC()
	update := bson.M{
		"$set": bson.M{"answer_count": answerCount, "last_activity_at": now, "updated_at": now},
	}
	if answer.IsAccepted {
		update["$unset"] = bson.M{"accepted_answer_id": ""}
	}
	if err := db.UpdateByID(ctx, database.Questions, answer.QuestionID, update); err != nil {
		return fmt.Errorf("synchronize question after answer deletion: %w", err)
	}
	if err := storage.DeleteAttachments(ctx, db, answer.Attachments); err != nil {
		return fmt.Errorf("delete answer attachments: %w", err)
	}
	return nil
}

func deleteForumQuestionCascade(ctx context.Context, db *database.DB, question models.Question) error {
	cursor, err := db.Collection(database.Answers).Find(ctx, bson.M{"question_id": question.ID})
	if err != nil {
		return fmt.Errorf("list question answers: %w", err)
	}
	var answers []models.Answer
	if err := cursor.All(ctx, &answers); err != nil {
		_ = cursor.Close(ctx)
		return fmt.Errorf("decode question answers: %w", err)
	}
	_ = cursor.Close(ctx)

	answerIDs := make([]uuid.UUID, 0, len(answers))
	voteKeys := make([]string, 0, len(answers)+1)
	attachments := append([]models.Attachment(nil), question.Attachments...)
	voteKeys = append(voteKeys, forumTargetKey("QUESTION", question.ID))
	for _, answer := range answers {
		answerIDs = append(answerIDs, answer.ID)
		voteKeys = append(voteKeys, forumTargetKey("ANSWER", answer.ID))
		attachments = append(attachments, answer.Attachments...)
	}

	if err := db.DeleteMany(ctx, database.ForumComments, bson.M{"question_id": question.ID}); err != nil {
		return fmt.Errorf("delete question comments: %w", err)
	}
	if len(answerIDs) > 0 {
		if err := db.DeleteMany(ctx, database.ForumComments, bson.M{"answer_id": bson.M{"$in": answerIDs}}); err != nil {
			return fmt.Errorf("delete answer comments: %w", err)
		}
	}
	if err := db.DeleteMany(ctx, database.ForumVotes, bson.M{"target_key": bson.M{"$in": voteKeys}}); err != nil {
		return fmt.Errorf("delete question votes: %w", err)
	}
	if err := db.DeleteMany(ctx, database.QuestionViews, bson.M{"question_id": question.ID}); err != nil {
		return fmt.Errorf("delete question views: %w", err)
	}
	if err := db.DeleteMany(ctx, database.Answers, bson.M{"question_id": question.ID}); err != nil {
		return fmt.Errorf("delete question answers: %w", err)
	}
	if err := db.DeleteByID(ctx, database.Questions, question.ID); err != nil {
		return fmt.Errorf("delete question: %w", err)
	}
	if err := storage.DeleteAttachments(ctx, db, attachments); err != nil {
		return fmt.Errorf("delete question attachments: %w", err)
	}
	return nil
}

func synchronizeForumCommentCount(ctx context.Context, db *database.DB, collection string, id uuid.UUID, targetField string) error {
	count, err := db.Collection(database.ForumComments).CountDocuments(ctx, bson.M{targetField: id})
	if err != nil {
		return err
	}
	return db.UpdateByID(ctx, collection, id, bson.M{"$set": bson.M{"comment_count": count}})
}

func deleteForumCommentsByAuthor(ctx context.Context, db *database.DB, authorID uuid.UUID) error {
	cursor, err := db.Collection(database.ForumComments).Find(ctx, bson.M{"author_id": authorID})
	if err != nil {
		return err
	}
	var comments []models.ForumComment
	if err := cursor.All(ctx, &comments); err != nil {
		_ = cursor.Close(ctx)
		return err
	}
	_ = cursor.Close(ctx)

	deleted := make(map[string]struct{})
	affectedAnswers := make(map[string]uuid.UUID)
	affectedQuestions := make(map[string]uuid.UUID)
	for _, comment := range comments {
		if _, exists := deleted[comment.ID.String()]; exists {
			continue
		}
		ids, err := descendantCommentIDs(ctx, db, comment.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			deleted[id.String()] = struct{}{}
		}
		if err := db.DeleteMany(ctx, database.ForumComments, bson.M{"_id": bson.M{"$in": ids}}); err != nil {
			return err
		}
		if comment.AnswerID != nil {
			affectedAnswers[comment.AnswerID.String()] = *comment.AnswerID
		} else if comment.QuestionID != nil {
			affectedQuestions[comment.QuestionID.String()] = *comment.QuestionID
		}
	}
	for _, answerID := range affectedAnswers {
		if err := synchronizeForumCommentCount(ctx, db, database.Answers, answerID, "answer_id"); err != nil && !database.IsNotFound(err) {
			return fmt.Errorf("synchronize answer comment count: %w", err)
		}
	}
	for _, questionID := range affectedQuestions {
		if err := synchronizeForumCommentCount(ctx, db, database.Questions, questionID, "question_id"); err != nil && !database.IsNotFound(err) {
			return fmt.Errorf("synchronize question comment count: %w", err)
		}
	}
	return nil
}

func deleteUserCascade(ctx context.Context, db *database.DB, user models.User) error {
	questionCursor, err := db.Collection(database.Questions).Find(ctx, bson.M{"author_id": user.ID})
	if err != nil {
		return err
	}
	var questions []models.Question
	if err := questionCursor.All(ctx, &questions); err != nil {
		_ = questionCursor.Close(ctx)
		return err
	}
	_ = questionCursor.Close(ctx)
	for _, question := range questions {
		if err := deleteForumQuestionCascade(ctx, db, question); err != nil {
			return err
		}
	}

	answerCursor, err := db.Collection(database.Answers).Find(ctx, bson.M{"author_id": user.ID})
	if err != nil {
		return err
	}
	var answers []models.Answer
	if err := answerCursor.All(ctx, &answers); err != nil {
		_ = answerCursor.Close(ctx)
		return err
	}
	_ = answerCursor.Close(ctx)
	for _, answer := range answers {
		if err := deleteForumAnswerCascade(ctx, db, answer); err != nil {
			return err
		}
	}
	if err := deleteForumCommentsByAuthor(ctx, db, user.ID); err != nil {
		return err
	}
	if err := db.DeleteMany(ctx, database.ForumVotes, bson.M{"user_id": user.ID}); err != nil {
		return err
	}

	messageCursor, err := db.Collection(database.Messages).Find(ctx, bson.M{"sender_id": user.ID})
	if err != nil {
		return err
	}
	var sentMessages []models.Message
	if err := messageCursor.All(ctx, &sentMessages); err != nil {
		_ = messageCursor.Close(ctx)
		return err
	}
	_ = messageCursor.Close(ctx)
	if err := db.DeleteMany(ctx, database.Messages, bson.M{"sender_id": user.ID}); err != nil {
		return err
	}
	for _, message := range sentMessages {
		if err := storage.DeleteAttachments(ctx, db, message.Attachments); err != nil {
			return err
		}
	}

	ownedCursor, err := db.Collection(database.Chats).Find(ctx, bson.M{"owner_id": user.ID})
	if err != nil {
		return err
	}
	var ownedChats []models.Chat
	if err := ownedCursor.All(ctx, &ownedChats); err != nil {
		_ = ownedCursor.Close(ctx)
		return err
	}
	_ = ownedCursor.Close(ctx)
	for _, chat := range ownedChats {
		if err := deleteChatCascade(ctx, db, chat); err != nil {
			return err
		}
	}

	directCursor, err := db.Collection(database.Chats).Find(ctx, bson.M{"ctype": choices.CDM, "user_ids": user.ID})
	if err != nil {
		return err
	}
	var directChats []models.Chat
	if err := directCursor.All(ctx, &directChats); err != nil {
		_ = directCursor.Close(ctx)
		return err
	}
	_ = directCursor.Close(ctx)
	for _, chat := range directChats {
		if err := deleteChatCascade(ctx, db, chat); err != nil {
			return err
		}
	}

	if _, err := db.Collection(database.Chats).UpdateMany(
		ctx,
		bson.M{"ctype": choices.CGROUP, "user_ids": user.ID},
		bson.M{"$pull": bson.M{"user_ids": user.ID}, "$set": bson.M{"updated_at": time.Now().UTC()}},
	); err != nil {
		return err
	}
	if err := db.DeleteMany(ctx, database.OTPs, bson.M{"user_id": user.ID}); err != nil {
		return err
	}
	if err := db.DeleteByID(ctx, database.Users, user.ID); err != nil {
		return err
	}

	var attachmentErr error
	if user.ProfileAvatar != nil {
		attachmentErr = errors.Join(attachmentErr, storage.DeleteAttachments(ctx, db, []models.Attachment{*user.ProfileAvatar}))
	}
	if user.ProfileCover != nil {
		attachmentErr = errors.Join(attachmentErr, storage.DeleteAttachments(ctx, db, []models.Attachment{*user.ProfileCover}))
	}
	return attachmentErr
}
