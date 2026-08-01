package routes

import (
	"context"
	"fmt"
	"log"
	"mime"
	"mime/multipart"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/gofiber/fiber/v2"
	"github.com/gosimple/slug"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/middleware"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/paginator"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/internal/storage"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	questionMaxFiles = 10
	answerMaxFiles   = 10
	questionMaxTags  = 10
	questionMaxTitle = 1000
)

type questionListData struct {
	schemas.PaginatedResponseDataSchema
	Questions []models.Question `json:"questions"`
}

type answerListData struct {
	schemas.PaginatedResponseDataSchema
	Answers []models.Answer `json:"answers"`
}

type forumVoteInput struct {
	Value int `json:"value" validate:"oneof=-1 0 1"`
}

func forumTargetKey(target string, id uuid.UUID) string {
	return strings.ToUpper(target) + ":" + id.String()
}

func forumUser(ctx context.Context, db *database.DB, id uuid.UUID) (models.User, error) {
	var user models.User
	if err := db.FindOne(ctx, database.Users, bson.M{"_id": id}, &user); err != nil {
		return user, err
	}
	return user, nil
}

func hydrateQuestion(ctx context.Context, db *database.DB, question *models.Question, user *models.User) error {
	items := []models.Question{*question}
	if err := hydrateQuestionsBatch(ctx, db, items, user); err != nil {
		return err
	}
	*question = items[0]
	return nil
}

func normalizeTag(raw string) string {
	tag := strings.ToLower(strings.TrimSpace(raw))
	tag = strings.TrimLeft(tag, "#")
	tag = strings.ReplaceAll(tag, "_", "-")
	var b strings.Builder
	lastDash := false
	for _, r := range tag {
		valid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.'
		if !valid {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
			continue
		}
		if r == '-' {
			if b.Len() == 0 || lastDash {
				continue
			}
			lastDash = true
		} else {
			lastDash = false
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "-.")
}

func normalizeTags(values []string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, questionMaxTags)
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			tag := normalizeTag(part)
			if len(tag) < 2 || len(tag) > 35 {
				continue
			}
			if _, exists := seen[tag]; exists {
				continue
			}
			seen[tag] = struct{}{}
			result = append(result, tag)
			if len(result) == questionMaxTags {
				return result
			}
		}
	}
	return result
}

func cleanText(value string) string { return strings.TrimSpace(strings.ReplaceAll(value, "\x00", "")) }

func formValue(values map[string][]string, key string) string {
	if list := values[key]; len(list) > 0 {
		return list[0]
	}
	return ""
}

func formTags(values map[string][]string) []string {
	all := append([]string{}, values["tags"]...)
	all = append(all, values["tags[]"]...)
	return normalizeTags(all)
}

func validateQuestionInput(title, body string, tags []string) *utils.ErrorResponse {
	fields := map[string]string{}
	if len([]rune(title)) < 10 || len([]rune(title)) > questionMaxTitle {
		fields["title"] = "Title must contain 10 to 1000 characters"
	}
	if len([]rune(body)) < 20 || len([]rune(body)) > 100000 {
		fields["body"] = "Question body must contain 20 to 100000 characters"
	}
	if len(tags) == 0 || len(tags) > questionMaxTags {
		fields["tags"] = "Add between 1 and 10 hashtags"
	}
	if len(fields) == 0 {
		return nil
	}
	err := utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid question", fields)
	return &err
}

func validateAnswerBody(body string) *utils.ErrorResponse {
	if len([]rune(body)) >= 10 && len([]rune(body)) <= 100000 {
		return nil
	}
	err := utils.RequestErr(utils.ERR_INVALID_ENTRY, "Invalid answer", map[string]string{"body": "Answer must contain 10 to 100000 characters"})
	return &err
}

func questionViewerKey(c *fiber.Ctx) string {
	ip := strings.TrimSpace(c.IP())
	if ip == "" {
		ip = "unknown"
	}
	return "ip:" + middleware.PrivacyDigest(ip)
}

func recordUniqueQuestionView(ctx context.Context, db *database.DB, c *fiber.Ctx, question *models.Question) {
	view := models.QuestionView{
		BaseModel:  models.NewBaseModel(),
		QuestionID: question.ID,
		ViewerKey:  questionViewerKey(c),
	}
	insertErr := db.Insert(ctx, database.QuestionViews, &view)
	if insertErr == nil {
		// Increment only after the unique viewer document is inserted. Decode only
		// the counter instead of the complete question document.
		var updated struct {
			ViewCount int `bson:"view_count"`
		}
		err := db.Collection(database.Questions).FindOneAndUpdate(
			ctx,
			bson.M{"_id": question.ID},
			bson.M{"$inc": bson.M{"view_count": 1}, "$set": bson.M{"view_count_mode": 4}},
			options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(bson.M{"view_count": 1}),
		).Decode(&updated)
		if err == nil {
			question.ViewCount = updated.ViewCount
			question.ViewCountMode = 4
			return
		}
		// Do not retain the uniqueness marker when the denormalized counter failed:
		// a later request must be able to retry the increment.
		if rollbackErr := db.DeleteByID(ctx, database.QuestionViews, view.ID); rollbackErr != nil {
			log.Printf("rollback question view %s after counter failure: %v", view.ID.String(), rollbackErr)
		}
		return
	}
	// The question was already loaded above, so a duplicate unique-view write
	// needs no follow-up read. This removes one MongoDB round trip from repeat
	// visits, which are the common path.
	if mongo.IsDuplicateKeyError(insertErr) {
		question.ViewCountMode = 4
	}
}

var relatedTitleStopWords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "does": {}, "for": {}, "how": {}, "in": {}, "is": {}, "of": {}, "on": {}, "the": {}, "to": {}, "what": {}, "when": {}, "where": {}, "which": {}, "why": {}, "with": {},
	"cho": {}, "có": {}, "của": {}, "đó": {}, "là": {}, "một": {}, "nào": {}, "này": {}, "như": {}, "sao": {}, "tại": {}, "thế": {}, "trong": {}, "và": {}, "với": {},
}

func titleTerms(value string) []string {
	seen := map[string]struct{}{}
	terms := make([]string, 0, 16)
	var word []rune
	flush := func() {
		if len(word) < 2 {
			word = word[:0]
			return
		}
		term := strings.ToLower(string(word))
		word = word[:0]
		if _, ignored := relatedTitleStopWords[term]; ignored {
			return
		}
		if _, exists := seen[term]; exists {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			word = append(word, r)
		} else {
			flush()
		}
	}
	flush()
	return terms
}

type relatedQuestionMatcher struct {
	tags  map[string]struct{}
	terms []string
}

func newRelatedQuestionMatcher(source models.Question) relatedQuestionMatcher {
	tags := make(map[string]struct{}, len(source.Tags))
	for _, tag := range source.Tags {
		tags[tag] = struct{}{}
	}
	return relatedQuestionMatcher{tags: tags, terms: titleTerms(source.Title)}
}

func (matcher relatedQuestionMatcher) Score(candidate models.Question) float64 {
	tagOverlap := 0
	for _, tag := range candidate.Tags {
		if _, ok := matcher.tags[tag]; ok {
			tagOverlap++
		}
	}
	candidateTerms := titleTerms(candidate.Title)
	candidateSet := make(map[string]struct{}, len(candidateTerms))
	for _, term := range candidateTerms {
		candidateSet[term] = struct{}{}
	}
	titleOverlap := 0
	for _, term := range matcher.terms {
		if _, ok := candidateSet[term]; ok {
			titleOverlap++
		}
	}
	union := len(matcher.terms) + len(candidateTerms) - titleOverlap
	titleSimilarity := 0.0
	if union > 0 {
		titleSimilarity = float64(titleOverlap) / float64(union)
	}
	return float64(tagOverlap)*10 + titleSimilarity*8
}

func (endpoint Endpoint) RetrieveQuestions(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	search := cleanText(c.Query("q"))
	if len([]rune(search)) > 200 {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Search text must not exceed 200 characters"))
	}
	tag := normalizeTag(c.Query("tag"))
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "all")))
	sortBy := strings.ToLower(strings.TrimSpace(c.Query("sort", "active")))

	if strings.HasPrefix(search, "#") && tag == "" && !strings.Contains(search, " ") {
		tag = normalizeTag(search)
		search = ""
	}
	if status != "all" && status != "answered" && status != "unanswered" && status != "accepted" {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "status must be all, answered, unanswered, or accepted"))
	}
	if sortBy != "active" && sortBy != "newest" && sortBy != "votes" && sortBy != "unanswered" {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "sort must be active, newest, votes, or unanswered"))
	}

	and := make([]bson.M, 0, 4)
	if search != "" {
		// The compound text index avoids three unbounded case-insensitive regex
		// scans across title, body, and tags.
		and = append(and, bson.M{"$text": bson.M{"$search": search}})
	}
	if tag != "" {
		and = append(and, bson.M{"tags": tag})
	}
	if author := strings.TrimSpace(c.Query("author")); author != "" {
		ctx, cancel := db.Context()
		var authorUser models.User
		err := db.FindOne(ctx, database.Users, bson.M{"username": strings.ToLower(author)}, &authorUser)
		cancel()
		if err != nil {
			and = append(and, bson.M{"_id": bson.M{"$exists": false}})
		} else {
			and = append(and, bson.M{"author_id": authorUser.ID})
		}
	}
	switch status {
	case "answered":
		and = append(and, bson.M{"answer_count": bson.M{"$gt": 0}})
	case "unanswered":
		and = append(and, bson.M{"answer_count": 0})
	case "accepted":
		and = append(and, bson.M{"accepted_answer_id": bson.M{"$exists": true}})
	}
	if sortBy == "unanswered" {
		and = append(and, bson.M{"answer_count": 0})
	}
	filter := bson.M{}
	if len(and) == 1 {
		filter = and[0]
	} else if len(and) > 1 {
		filter = bson.M{"$and": and}
	}

	sortSpec := bson.D{{Key: "last_activity_at", Value: -1}}
	switch sortBy {
	case "newest", "unanswered":
		sortSpec = bson.D{{Key: "created_at", Value: -1}}
	case "votes":
		sortSpec = bson.D{{Key: "score", Value: -1}, {Key: "created_at", Value: -1}}
	}
	questions := []models.Question{}
	findOptions := options.Find().SetSort(sortSpec).SetProjection(questionListProjection)
	if search != "" && sortBy == "active" {
		findOptions.SetSort(bson.D{{Key: "search_score", Value: bson.M{"$meta": "textScore"}}, {Key: "last_activity_at", Value: -1}})
		projection := bson.M{}
		for key, value := range questionListProjection {
			projection[key] = value
		}
		projection["search_score"] = bson.M{"$meta": "textScore"}
		findOptions.SetProjection(projection)
	}
	query := &paginator.MongoQuery{
		Collection: db.Collection(database.Questions),
		Filter:     filter,
		Options:    findOptions,
		After: func(ctx context.Context, destination any) error {
			return hydrateQuestionsBatch(ctx, db, *destination.(*[]models.Question), user)
		},
	}
	page, errData := paginator.PaginateDB(query, c, &questions, paginator.Options{DefaultPageSize: 20, MaxPageSize: 50})
	if errData != nil {
		return c.Status(paginator.ErrorStatus(errData)).JSON(errData)
	}
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Questions fetched", "data": questionListData{PaginatedResponseDataSchema: *page, Questions: questions}})
}

func (endpoint Endpoint) CreateQuestion(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data for questions"))
	}
	title := cleanText(formValue(form.Value, "title"))
	body := cleanText(formValue(form.Value, "body"))
	tags := formTags(form.Value)
	if errData := validateQuestionInput(title, body, tags); errData != nil {
		return c.Status(422).JSON(errData)
	}
	files := append([]*multipart.FileHeader{}, form.File["files"]...)
	files = append(files, form.File["files[]"]...)
	ctx, cancel := db.FileContext()
	defer cancel()
	attachments, saveErr := storage.SaveFiles(ctx, db, user.ID, "question", files, questionMaxFiles, storage.DefaultMaxFileBytes)
	if saveErr != nil {
		return attachmentUploadError(c, saveErr, "")
	}
	base := models.NewBaseModel()
	slugBase := slug.Make(title)
	if slugBase == "" {
		slugBase = "question"
	}
	if len(slugBase) > 90 {
		slugBase = strings.Trim(slugBase[:90], "-")
	}
	question := models.Question{
		BaseModel:      base,
		AuthorID:       user.ID,
		AuthorObj:      *user,
		Title:          title,
		Body:           body,
		Slug:           slugBase + "-" + strings.ToLower(base.ID.String()[:8]),
		Tags:           tags,
		Attachments:    attachments,
		LastActivityAt: base.CreatedAt,
	}
	if err := db.Insert(ctx, database.Questions, &question); err != nil {
		if cleanupErr := storage.DeleteAttachments(ctx, db, attachments); cleanupErr != nil {
			log.Printf("cleanup question attachments after insert failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create question"))
	}
	invalidateForumTagCache()
	return c.Status(201).JSON(fiber.Map{"status": "success", "message": "Question posted", "data": question.Init()})
}

func (endpoint Endpoint) RetrieveQuestion(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	ctx, cancel := db.Context()
	defer cancel()
	var question models.Question
	if err := db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question); err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	recordUniqueQuestionView(ctx, db, c, &question)
	if err := hydrateQuestion(ctx, db, &question, user); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load question author"))
	}
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Question fetched", "data": question.Init()})
}

func (endpoint Endpoint) RetrieveRelatedQuestions(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	ctx, cancel := db.Context()
	defer cancel()
	var source models.Question
	if err := db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &source); err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}

	terms := titleTerms(source.Title)
	searchTerms := make([]string, 0, 8)
	for _, term := range terms {
		if len([]rune(term)) >= 3 {
			searchTerms = append(searchTerms, term)
			if len(searchTerms) == 8 {
				break
			}
		}
	}
	if len(source.Tags) == 0 && len(searchTerms) == 0 {
		return c.JSON(fiber.Map{"status": "success", "message": "Related questions fetched", "data": fiber.Map{"questions": []models.Question{}}})
	}

	type candidateResult struct {
		questions []models.Question
		err       error
	}
	results := make(chan candidateResult, 2)
	queries := 0
	if len(source.Tags) > 0 {
		queries++
		go func() {
			filter := bson.M{"_id": bson.M{"$ne": source.ID}, "tags": bson.M{"$in": source.Tags}}
			cursor, err := db.Collection(database.Questions).Find(ctx, filter, options.Find().
				SetSort(bson.D{{Key: "last_activity_at", Value: -1}}).
				SetLimit(60).
				SetProjection(relatedQuestionProjection))
			if err != nil {
				results <- candidateResult{err: err}
				return
			}
			defer cursor.Close(ctx)
			var rows []models.Question
			err = cursor.All(ctx, &rows)
			results <- candidateResult{questions: rows, err: err}
		}()
	}
	if len(searchTerms) > 0 {
		queries++
		go func() {
			projection := bson.M{}
			for key, value := range relatedQuestionProjection {
				projection[key] = value
			}
			projection["search_score"] = bson.M{"$meta": "textScore"}
			filter := bson.M{"_id": bson.M{"$ne": source.ID}, "$text": bson.M{"$search": strings.Join(searchTerms, " ")}}
			cursor, err := db.Collection(database.Questions).Find(ctx, filter, options.Find().
				SetSort(bson.D{{Key: "search_score", Value: bson.M{"$meta": "textScore"}}, {Key: "last_activity_at", Value: -1}}).
				SetLimit(60).
				SetProjection(projection))
			if err != nil {
				results <- candidateResult{err: err}
				return
			}
			defer cursor.Close(ctx)
			var rows []models.Question
			err = cursor.All(ctx, &rows)
			results <- candidateResult{questions: rows, err: err}
		}()
	}

	candidatesByID := make(map[string]models.Question, 120)
	for i := 0; i < queries; i++ {
		result := <-results
		if result.err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load related questions"))
		}
		for _, candidate := range result.questions {
			candidatesByID[candidate.ID.String()] = candidate
		}
	}
	candidates := make([]models.Question, 0, len(candidatesByID))
	for _, candidate := range candidatesByID {
		candidates = append(candidates, candidate)
	}
	type scoredQuestion struct {
		Question models.Question
		Score    float64
	}
	matcher := newRelatedQuestionMatcher(source)
	scored := make([]scoredQuestion, 0, len(candidates))
	for i := range candidates {
		score := matcher.Score(candidates[i])
		if score > 0 {
			scored = append(scored, scoredQuestion{Question: candidates[i], Score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].Score == scored[j].Score {
			return scored[i].Question.LastActivityAt.After(scored[j].Question.LastActivityAt)
		}
		return scored[i].Score > scored[j].Score
	})
	limit := c.QueryInt("limit", 8)
	if limit < 1 {
		limit = 1
	}
	if limit > 20 {
		limit = 20
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}
	questions := make([]models.Question, 0, len(scored))
	for _, item := range scored {
		questions = append(questions, item.Question)
	}
	if err := hydrateQuestionsBatch(ctx, db, questions, user); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load related question authors"))
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Related questions fetched", "data": fiber.Map{"questions": questions}})
}

func (endpoint Endpoint) DeleteQuestion(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	ctx, cancel := db.Context()
	defer cancel()
	var question models.Question
	if db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	if question.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can delete this question"))
	}
	if err := deleteForumQuestionCascade(ctx, db, question); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete question"))
	}
	invalidateForumTagCache()
	return c.Status(200).JSON(middleware.OKResponse("Question deleted"))
}

func (endpoint Endpoint) RetrieveAnswers(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	ctx, cancel := db.Context()
	var question models.Question
	err := db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question)
	cancel()
	if err != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	answers := []models.Answer{}
	query := &paginator.MongoQuery{
		Collection: db.Collection(database.Answers),
		Filter:     bson.M{"question_id": question.ID},
		Options:    options.Find().SetSort(bson.D{{Key: "is_accepted", Value: -1}, {Key: "score", Value: -1}, {Key: "created_at", Value: 1}}),
		After: func(ctx context.Context, destination any) error {
			return hydrateAnswersBatch(ctx, db, *destination.(*[]models.Answer), user)
		},
	}
	page, errData := paginator.PaginateDB(query, c, &answers, paginator.Options{DefaultPageSize: 20, MaxPageSize: 100})
	if errData != nil {
		return c.Status(paginator.ErrorStatus(errData)).JSON(errData)
	}
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Answers fetched", "data": answerListData{PaginatedResponseDataSchema: *page, Answers: answers}})
}

func (endpoint Endpoint) CreateAnswer(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	form, err := c.MultipartForm()
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_REQUEST, "Use multipart/form-data for answers"))
	}
	body := cleanText(formValue(form.Value, "body"))
	if errData := validateAnswerBody(body); errData != nil {
		return c.Status(422).JSON(errData)
	}
	ctx, cancel := db.FileContext()
	defer cancel()
	var question models.Question
	if db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	files := append([]*multipart.FileHeader{}, form.File["files"]...)
	files = append(files, form.File["files[]"]...)
	attachments, saveErr := storage.SaveFiles(ctx, db, user.ID, "answer", files, answerMaxFiles, storage.DefaultMaxFileBytes)
	if saveErr != nil {
		return attachmentUploadError(c, saveErr, "")
	}
	answer := models.Answer{BaseModel: models.NewBaseModel(), QuestionID: question.ID, AuthorID: user.ID, AuthorObj: *user, Body: body, Attachments: attachments}
	if err := db.Insert(ctx, database.Answers, &answer); err != nil {
		if cleanupErr := storage.DeleteAttachments(ctx, db, attachments); cleanupErr != nil {
			log.Printf("cleanup answer attachments after insert failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to post answer"))
	}
	if _, err := db.Collection(database.Questions).UpdateByID(ctx, question.ID, bson.M{"$inc": bson.M{"answer_count": 1}, "$set": bson.M{"last_activity_at": answer.CreatedAt, "updated_at": answer.CreatedAt}}); err != nil {
		if rollbackErr := db.DeleteByID(ctx, database.Answers, answer.ID); rollbackErr != nil {
			log.Printf("rollback answer %s after question counter failure: %v", answer.ID.String(), rollbackErr)
		}
		if cleanupErr := storage.DeleteAttachments(ctx, db, attachments); cleanupErr != nil {
			log.Printf("cleanup answer attachments after counter failure: %v", cleanupErr)
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question answer count"))
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "message": "Answer posted", "data": answer.Init()})
}

func (endpoint Endpoint) DeleteAnswer(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}
	ctx, cancel := db.Context()
	defer cancel()
	var answer models.Answer
	if db.FindOne(ctx, database.Answers, bson.M{"_id": answerID}, &answer) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer not found"))
	}
	if answer.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the author can delete this answer"))
	}
	if err := deleteForumAnswerCascade(ctx, db, answer); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to delete answer"))
	}
	return c.Status(200).JSON(middleware.OKResponse("Answer deleted"))
}

func (endpoint Endpoint) VoteQuestion(c *fiber.Ctx) error {
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	var question models.Question
	if endpoint.DB.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	return endpoint.voteForumTarget(c, "QUESTION", question.ID, question.AuthorID, database.Questions)
}

func (endpoint Endpoint) VoteAnswer(c *fiber.Ctx) error {
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	var answer models.Answer
	if endpoint.DB.FindOne(ctx, database.Answers, bson.M{"_id": answerID}, &answer) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer not found"))
	}
	return endpoint.voteForumTarget(c, "ANSWER", answer.ID, answer.AuthorID, database.Answers)
}

func restoreForumVote(ctx context.Context, db *database.DB, userID uuid.UUID, key string, previous models.ForumVote, existed bool) {
	filter := bson.M{"user_id": userID, "target_key": key}
	if !existed {
		if err := db.DeleteMany(ctx, database.ForumVotes, filter); err != nil {
			log.Printf("rollback newly-created vote %s: %v", key, err)
		}
		return
	}
	update := bson.M{
		"$set": bson.M{
			"user_id": previous.UserID, "target_id": previous.TargetID, "target": previous.Target,
			"target_key": previous.TargetKey, "value": previous.Value, "updated_at": previous.UpdatedAt,
		},
		"$setOnInsert": bson.M{"_id": previous.ID, "created_at": previous.CreatedAt},
	}
	if _, err := db.Collection(database.ForumVotes).UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true)); err != nil {
		log.Printf("restore vote %s: %v", key, err)
	}
}

func (endpoint Endpoint) voteForumTarget(c *fiber.Ctx, target string, targetID, authorID uuid.UUID, collection string) error {
	user := middleware.RequestUser(c)
	if user.ID.String() == authorID.String() {
		return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "You cannot vote on your own content"))
	}
	data := forumVoteInput{}
	if errCode, errData := utils.ValidateRequest(c, &data); errData != nil {
		return c.Status(*errCode).JSON(errData)
	}

	key := forumTargetKey(target, targetID)
	unlock := lockForumMutation(key)
	defer unlock()

	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	var previous models.ForumVote
	err := endpoint.DB.FindOne(ctx, database.ForumVotes, bson.M{"user_id": user.ID, "target_key": key}, &previous)
	existed := err == nil
	if err != nil && !database.IsNotFound(err) {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load current vote"))
	}
	oldValue := 0
	if existed {
		oldValue = previous.Value
	}
	if data.Value == oldValue {
		var current struct {
			Score int `bson:"score"`
		}
		if err := endpoint.DB.FindOne(ctx, collection, bson.M{"_id": targetID}, &current); err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load current score"))
		}
		return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Vote unchanged", "data": fiber.Map{"score": current.Score, "current_vote": data.Value}})
	}

	filter := bson.M{"user_id": user.ID, "target_key": key}
	now := time.Now().UTC()
	switch {
	case data.Value == 0:
		result, deleteErr := endpoint.DB.Collection(database.ForumVotes).DeleteOne(ctx, filter)
		if deleteErr != nil || result.DeletedCount != 1 {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to remove vote"))
		}
	case !existed:
		vote := models.ForumVote{BaseModel: models.NewBaseModel(), UserID: user.ID, TargetID: targetID, Target: target, TargetKey: key, Value: data.Value}
		if err := endpoint.DB.Insert(ctx, database.ForumVotes, &vote); err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to save vote"))
		}
	default:
		result, updateErr := endpoint.DB.Collection(database.ForumVotes).UpdateOne(ctx, filter, bson.M{"$set": bson.M{"value": data.Value, "updated_at": now}})
		if updateErr != nil || result.MatchedCount != 1 {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update vote"))
		}
	}

	delta := data.Value - oldValue
	var updated struct {
		Score int `bson:"score"`
	}
	updateErr := endpoint.DB.Collection(collection).FindOneAndUpdate(
		ctx,
		bson.M{"_id": targetID},
		bson.M{"$inc": bson.M{"score": delta}, "$set": bson.M{"updated_at": now}},
		options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(bson.M{"score": 1}),
	).Decode(&updated)
	if updateErr != nil {
		restoreForumVote(ctx, endpoint.DB, user.ID, key, previous, existed)
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update score"))
	}
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Vote saved", "data": fiber.Map{"score": updated.Score, "current_vote": data.Value}})
}

func restoreAcceptedAnswer(ctx context.Context, db *database.DB, questionID uuid.UUID, previous *uuid.UUID, now time.Time) {
	if previous == nil {
		if _, err := db.Collection(database.Questions).UpdateByID(ctx, questionID, bson.M{"$unset": bson.M{"accepted_answer_id": ""}, "$set": bson.M{"updated_at": now, "last_activity_at": now}}); err != nil {
			log.Printf("restore question %s accepted-answer state: %v", questionID.String(), err)
		}
		return
	}
	if _, err := db.Collection(database.Questions).UpdateByID(ctx, questionID, bson.M{"$set": bson.M{"accepted_answer_id": *previous, "updated_at": now, "last_activity_at": now}}); err != nil {
		log.Printf("restore question %s accepted answer %s: %v", questionID.String(), previous.String(), err)
	}
}

func (endpoint Endpoint) AcceptAnswer(c *fiber.Ctx) error {
	db := endpoint.DB
	user := middleware.RequestUser(c)
	answerID := uuid.Parse(c.Params("answer_id"))
	if answerID == nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INVALID_VALUE, "Invalid answer ID"))
	}

	unlock := lockForumMutation("ACCEPT:" + c.Params("slug"))
	defer unlock()

	ctx, cancel := db.Context()
	defer cancel()
	var question models.Question
	if db.FindOne(ctx, database.Questions, bson.M{"slug": c.Params("slug")}, &question) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Question not found"))
	}
	if question.AuthorID.String() != user.ID.String() && !user.IsStaff {
		return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Only the question author can accept an answer"))
	}
	var answer models.Answer
	if db.FindOne(ctx, database.Answers, bson.M{"_id": answerID, "question_id": question.ID}, &answer) != nil {
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "Answer does not belong to this question"))
	}
	author, err := forumUser(ctx, db, answer.AuthorID)
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load answer author"))
	}
	answer.AuthorObj = author

	now := time.Now().UTC()
	previous := question.AcceptedAnswer
	unaccept := previous != nil && previous.String() == answerID.String()
	if unaccept {
		if err := db.UpdateByID(ctx, database.Answers, answer.ID, bson.M{"$set": bson.M{"is_accepted": false, "updated_at": now}}); err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to clear accepted answer"))
		}
		if _, err := db.Collection(database.Questions).UpdateByID(ctx, question.ID, bson.M{"$unset": bson.M{"accepted_answer_id": ""}, "$set": bson.M{"updated_at": now, "last_activity_at": now}}); err != nil {
			if _, rollbackErr := db.Collection(database.Answers).UpdateByID(ctx, answer.ID, bson.M{"$set": bson.M{"is_accepted": true, "updated_at": now}}); rollbackErr != nil {
				log.Printf("restore accepted answer %s: %v", answer.ID.String(), rollbackErr)
			}
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question acceptance"))
		}
		answer.IsAccepted = false
		return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Accepted answer cleared", "data": answer.Init()})
	}

	if _, err := db.Collection(database.Questions).UpdateByID(ctx, question.ID, bson.M{"$set": bson.M{"accepted_answer_id": answer.ID, "updated_at": now, "last_activity_at": now}}); err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to update question acceptance"))
	}
	if previous != nil {
		if _, err := db.Collection(database.Answers).UpdateByID(ctx, *previous, bson.M{"$set": bson.M{"is_accepted": false, "updated_at": now}}); err != nil && !database.IsNotFound(err) {
			restoreAcceptedAnswer(ctx, db, question.ID, previous, now)
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to replace accepted answer"))
		}
	}
	if err := db.UpdateByID(ctx, database.Answers, answer.ID, bson.M{"$set": bson.M{"is_accepted": true, "updated_at": now}}); err != nil {
		if previous != nil {
			if _, rollbackErr := db.Collection(database.Answers).UpdateByID(ctx, *previous, bson.M{"$set": bson.M{"is_accepted": true, "updated_at": now}}); rollbackErr != nil {
				log.Printf("restore prior accepted answer %s: %v", previous.String(), rollbackErr)
			}
		}
		restoreAcceptedAnswer(ctx, db, question.ID, previous, now)
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to accept answer"))
	}
	answer.IsAccepted = true
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Answer accepted", "data": answer.Init()})
}

func (endpoint Endpoint) RetrieveForumTags(c *fiber.Ctx) error {
	ctx, cancel := endpoint.DB.Context()
	defer cancel()
	tags, err := loadForumTags(ctx, endpoint.DB)
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to load tags"))
	}
	filtered := filterForumTags(tags, normalizeTag(c.Query("q")), 100)
	c.Set(fiber.HeaderCacheControl, "public, max-age=30, stale-while-revalidate=60")
	return c.Status(200).JSON(fiber.Map{"status": "success", "message": "Tags fetched", "data": fiber.Map{"tags": filtered}})
}

func authorizeGridFile(ctx context.Context, db *database.DB, c *fiber.Ctx, info storage.GridFile) (*models.User, error) {
	purpose := strings.ToLower(strings.TrimSpace(info.Metadata.Purpose))
	if purpose == "question" || purpose == "answer" || purpose == "profile-avatar" || purpose == "profile-cover" {
		return nil, nil
	}

	token := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
	if token == "" {
		return nil, fiber.ErrUnauthorized
	}
	user, authErr := middleware.GetUser(token, db)
	if authErr != nil || user == nil {
		return nil, fiber.ErrUnauthorized
	}
	if purpose == "message" {
		var message models.Message
		if db.FindOne(ctx, database.Messages, bson.M{"attachments.id": info.ID.Hex()}, &message) != nil {
			return nil, mongo.ErrNoDocuments
		}
		var chat models.Chat
		filter := bson.M{"_id": message.ChatID, "$or": bson.A{bson.M{"owner_id": user.ID}, bson.M{"user_ids": user.ID}}}
		if db.FindOne(ctx, database.Chats, filter, &chat) != nil {
			return nil, fiber.ErrForbidden
		}
		return user, nil
	}
	if info.Metadata.OwnerID == nil || info.Metadata.OwnerID.String() != user.ID.String() {
		return nil, fiber.ErrForbidden
	}
	return user, nil
}

func (endpoint Endpoint) DownloadForumFile(c *fiber.Ctx) error {
	ctx, cancel := endpoint.DB.FileContext()
	info, err := storage.FindFile(ctx, endpoint.DB, c.Params("id"))
	if err != nil {
		cancel()
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "File not found"))
	}
	user, accessErr := authorizeGridFile(ctx, endpoint.DB, c, info)
	if accessErr != nil {
		cancel()
		if accessErr == fiber.ErrUnauthorized {
			return c.Status(401).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Authentication required"))
		}
		if accessErr == fiber.ErrForbidden {
			return c.Status(403).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "You cannot access this file"))
		}
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "File not found"))
	}
	stream, streamErr := storage.Bucket(endpoint.DB).OpenDownloadStream(ctx, info.ID)
	if streamErr != nil {
		cancel()
		return c.Status(404).JSON(utils.RequestErr(utils.ERR_NON_EXISTENT, "File not found"))
	}

	disposition := "inline"
	if c.QueryBool("download") || (!strings.HasPrefix(info.Metadata.ContentType, "image/") && info.Metadata.ContentType != "application/pdf") {
		disposition = "attachment"
	}
	c.Set(fiber.HeaderContentType, info.Metadata.ContentType)
	c.Set(fiber.HeaderContentLength, fmt.Sprintf("%d", info.Length))
	c.Set(fiber.HeaderContentDisposition, mime.FormatMediaType(disposition, map[string]string{"filename": info.Filename}))
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	if user == nil {
		c.Set(fiber.HeaderCacheControl, "public, max-age=3600, immutable")
		c.Set("Cross-Origin-Resource-Policy", "cross-origin")
	} else {
		c.Set(fiber.HeaderCacheControl, "private, no-store")
		c.Set("Cross-Origin-Resource-Policy", "same-site")
		c.Set("Vary", fiber.HeaderAuthorization)
	}
	c.Context().Response.SetBodyStream(&downloadStreamWithCancel{GridFSDownloadStream: stream, cancel: cancel}, int(info.Length))
	return nil
}
