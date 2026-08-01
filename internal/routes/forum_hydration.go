package routes

import (
	"context"
	"fmt"

	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// List projections deliberately omit attachment snapshots from collection pages.
// Attachments are only needed on the detail endpoint, and excluding them keeps
// MongoDB reads and JSON responses small when questions contain many files.
var questionListProjection = bson.M{
	"_id": 1, "created_at": 1, "updated_at": 1, "author_id": 1,
	"title": 1, "body": 1, "slug": 1, "tags": 1, "score": 1,
	"answer_count": 1, "comment_count": 1, "view_count": 1,
	"accepted_answer_id": 1, "last_activity_at": 1,
}

var relatedQuestionProjection = bson.M{
	"_id": 1, "created_at": 1, "updated_at": 1, "author_id": 1,
	"title": 1, "slug": 1, "tags": 1, "score": 1,
	"answer_count": 1, "view_count": 1, "accepted_answer_id": 1,
	"last_activity_at": 1,
}

var forumUserProjection = bson.M{
	"_id": 1, "first_name": 1, "last_name": 1, "username": 1,
	"profile_avatar": 1,
}

func uniqueUUIDs(ids []uuid.UUID) []uuid.UUID {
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

func loadForumUsers(ctx context.Context, db *database.DB, ids []uuid.UUID) (map[string]models.User, error) {
	ids = uniqueUUIDs(ids)
	usersByID := make(map[string]models.User, len(ids))
	if len(ids) == 0 {
		return usersByID, nil
	}

	cursor, err := db.Collection(database.Users).Find(
		ctx,
		bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(forumUserProjection),
	)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	users := make([]models.User, 0, len(ids))
	if err := cursor.All(ctx, &users); err != nil {
		return nil, err
	}

	for _, user := range users {
		usersByID[user.ID.String()] = user
	}

	return usersByID, nil
}

func loadForumVotes(ctx context.Context, db *database.DB, user *models.User, target string, ids []uuid.UUID) (map[string]int, error) {
	result := make(map[string]int, len(ids))
	if user == nil || user.ID == nil || len(ids) == 0 {
		return result, nil
	}
	keys := make([]string, 0, len(ids))
	for _, id := range uniqueUUIDs(ids) {
		keys = append(keys, forumTargetKey(target, id))
	}
	cursor, err := db.Collection(database.ForumVotes).Find(
		ctx,
		bson.M{"user_id": user.ID, "target_key": bson.M{"$in": keys}},
		options.Find().SetProjection(bson.M{"target_key": 1, "value": 1}),
	)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var votes []models.ForumVote
	if err := cursor.All(ctx, &votes); err != nil {
		return nil, err
	}
	for _, vote := range votes {
		result[vote.TargetKey] = vote.Value
	}
	return result, nil
}

func hydrateQuestionsBatch(ctx context.Context, db *database.DB, questions []models.Question, user *models.User) error {
	authorIDs := make([]uuid.UUID, 0, len(questions))
	questionIDs := make([]uuid.UUID, 0, len(questions))
	for _, question := range questions {
		authorIDs = append(authorIDs, question.AuthorID)
		questionIDs = append(questionIDs, question.ID)
	}
	users, err := loadForumUsers(ctx, db, authorIDs)
	if err != nil {
		return err
	}
	votes, err := loadForumVotes(ctx, db, user, "QUESTION", questionIDs)
	if err != nil {
		return err
	}
	for i := range questions {
		author, ok := users[questions[i].AuthorID.String()]
		if !ok {
			return fmt.Errorf("question author %s not found", questions[i].AuthorID.String())
		}
		questions[i].AuthorObj = author
		questions[i].CurrentUserVote = votes[forumTargetKey("QUESTION", questions[i].ID)]
		questions[i] = questions[i].Init()
	}
	return nil
}

func hydrateAnswersBatch(ctx context.Context, db *database.DB, answers []models.Answer, user *models.User) error {
	authorIDs := make([]uuid.UUID, 0, len(answers))
	answerIDs := make([]uuid.UUID, 0, len(answers))
	for _, answer := range answers {
		authorIDs = append(authorIDs, answer.AuthorID)
		answerIDs = append(answerIDs, answer.ID)
	}
	users, err := loadForumUsers(ctx, db, authorIDs)
	if err != nil {
		return err
	}
	votes, err := loadForumVotes(ctx, db, user, "ANSWER", answerIDs)
	if err != nil {
		return err
	}
	for i := range answers {
		author, ok := users[answers[i].AuthorID.String()]
		if !ok {
			return fmt.Errorf("answer author %s not found", answers[i].AuthorID.String())
		}
		answers[i].AuthorObj = author
		answers[i].CurrentUserVote = votes[forumTargetKey("ANSWER", answers[i].ID)]
		answers[i] = answers[i].Init()
	}
	return nil
}

func hydrateForumCommentsBatch(ctx context.Context, db *database.DB, comments []models.ForumComment) error {
	userIDs := make([]uuid.UUID, 0, len(comments)*2)
	for _, comment := range comments {
		userIDs = append(userIDs, comment.AuthorID)
		if comment.ReplyToID != nil {
			userIDs = append(userIDs, *comment.ReplyToID)
		}
	}
	users, err := loadForumUsers(ctx, db, userIDs)
	if err != nil {
		return err
	}
	for i := range comments {
		author, ok := users[comments[i].AuthorID.String()]
		if !ok {
			return fmt.Errorf("comment author %s not found", comments[i].AuthorID.String())
		}
		comments[i].AuthorObj = author
		if comments[i].ReplyToID != nil {
			if replyTo, exists := users[(*comments[i].ReplyToID).String()]; exists {
				comments[i].ReplyToObj = &replyTo
			}
		}
		comments[i] = comments[i].Init()
	}
	return nil
}
