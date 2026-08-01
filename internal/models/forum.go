package models

import (
	"strings"
	"time"

	"github.com/pborman/uuid"
)

// Attachment is a lightweight reference to a file persisted in MongoDB GridFS.
// The file bytes are stored in the forum_uploads bucket; this snapshot is stored
// on questions, answers, and messages so list endpoints do not need extra joins.
type Attachment struct {
	ID          string    `bson:"id" json:"id"`
	Name        string    `bson:"name" json:"name"`
	ContentType string    `bson:"content_type" json:"content_type"`
	Size        int64     `bson:"size" json:"size"`
	Kind        string    `bson:"kind" json:"kind"`
	CreatedAt   time.Time `bson:"created_at" json:"created_at"`
}

func (a Attachment) IsImage() bool { return strings.HasPrefix(a.ContentType, "image/") }
func (a Attachment) URL() string {
	if strings.TrimSpace(a.ID) == "" {
		return ""
	}
	return "/api/v1/files/" + a.ID
}

type Question struct {
	BaseModel       `bson:",inline"`
	AuthorID        uuid.UUID      `bson:"author_id" json:"-"`
	AuthorObj       User           `bson:"-" json:"-"`
	Author          UserDataSchema `bson:"-" json:"author"`
	Title           string         `bson:"title" json:"title"`
	Body            string         `bson:"body" json:"body"`
	Slug            string         `bson:"slug" json:"slug"`
	Tags            []string       `bson:"tags" json:"tags"`
	Attachments     []Attachment   `bson:"attachments,omitempty" json:"attachments"`
	Score           int            `bson:"score" json:"score"`
	AnswerCount     int            `bson:"answer_count" json:"answer_count"`
	CommentCount    int            `bson:"comment_count" json:"comment_count"`
	ViewCount       int            `bson:"view_count" json:"view_count"`
	ViewCountMode   int            `bson:"view_count_mode,omitempty" json:"-"`
	AcceptedAnswer  *uuid.UUID     `bson:"accepted_answer_id,omitempty" json:"accepted_answer_id"`
	LastActivityAt  time.Time      `bson:"last_activity_at" json:"last_activity_at"`
	CurrentUserVote int            `bson:"-" json:"current_user_vote"`
}

func (q Question) Init() Question {
	q.Author = q.Author.Init(q.AuthorObj)
	if q.Tags == nil {
		q.Tags = []string{}
	}
	if q.Attachments == nil {
		q.Attachments = []Attachment{}
	}
	return q
}

type Answer struct {
	BaseModel       `bson:",inline"`
	QuestionID      uuid.UUID      `bson:"question_id" json:"question_id"`
	AuthorID        uuid.UUID      `bson:"author_id" json:"-"`
	AuthorObj       User           `bson:"-" json:"-"`
	Author          UserDataSchema `bson:"-" json:"author"`
	Body            string         `bson:"body" json:"body"`
	Attachments     []Attachment   `bson:"attachments,omitempty" json:"attachments"`
	Score           int            `bson:"score" json:"score"`
	IsAccepted      bool           `bson:"is_accepted" json:"is_accepted"`
	CommentCount    int            `bson:"comment_count" json:"comment_count"`
	CurrentUserVote int            `bson:"-" json:"current_user_vote"`
}

func (a Answer) Init() Answer {
	a.Author = a.Author.Init(a.AuthorObj)
	if a.Attachments == nil {
		a.Attachments = []Attachment{}
	}
	return a
}

// ForumComment is a Stack Exchange-style flat comment. ParentID may point to
// any other comment, allowing unlimited reply chains while the UI renders all
// comments at the same visual level.
type ForumComment struct {
	BaseModel   `bson:",inline"`
	QuestionID  *uuid.UUID      `bson:"question_id,omitempty" json:"question_id,omitempty"`
	AnswerID    *uuid.UUID      `bson:"answer_id,omitempty" json:"answer_id,omitempty"`
	AuthorID    uuid.UUID       `bson:"author_id" json:"-"`
	AuthorObj   User            `bson:"-" json:"-"`
	Author      UserDataSchema  `bson:"-" json:"author"`
	Body        string          `bson:"body" json:"body"`
	ParentID    *uuid.UUID      `bson:"parent_id,omitempty" json:"parent_id,omitempty"`
	AncestorIDs []uuid.UUID     `bson:"ancestor_ids,omitempty" json:"-"`
	ReplyToID   *uuid.UUID      `bson:"reply_to_id,omitempty" json:"reply_to_id,omitempty"`
	ReplyToObj  *User           `bson:"-" json:"-"`
	ReplyTo     *UserDataSchema `bson:"-" json:"reply_to,omitempty"`
}

func (c ForumComment) Init() ForumComment {
	c.Author = c.Author.Init(c.AuthorObj)
	if c.ReplyToObj != nil {
		replyTo := UserDataSchema{}.Init(*c.ReplyToObj)
		c.ReplyTo = &replyTo
	}
	return c
}

// QuestionView records one unique view per client IP address. The unique
// database index prevents repeat requests from the same IP from incrementing
// a question more than once.
type QuestionView struct {
	BaseModel  `bson:",inline"`
	QuestionID uuid.UUID `bson:"question_id" json:"question_id"`
	ViewerKey  string    `bson:"viewer_key" json:"-"`
}

type ForumVote struct {
	BaseModel `bson:",inline"`
	UserID    uuid.UUID `bson:"user_id" json:"-"`
	TargetID  uuid.UUID `bson:"target_id" json:"-"`
	Target    string    `bson:"target" json:"target"`
	TargetKey string    `bson:"target_key" json:"-"`
	Value     int       `bson:"value" json:"value"`
}

type TagStat struct {
	Name          string    `bson:"_id" json:"name"`
	QuestionCount int       `bson:"question_count" json:"question_count"`
	LastUsedAt    time.Time `bson:"last_used_at" json:"last_used_at"`
}
