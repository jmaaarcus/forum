package models

import (
	"github.com/jmaaarcus/forum/internal/models/choices"
	"github.com/pborman/uuid"
)

type LatestMessageSchema struct {
	Sender      UserDataSchema `json:"sender"`
	Text        *string        `json:"text"`
	Attachments []Attachment   `json:"attachments"`
}

type Chat struct {
	BaseModel     `bson:",inline"`
	OwnerID       uuid.UUID              `bson:"owner_id" json:"-"`
	OwnerObj      User                   `bson:"-" json:"-"`
	Owner         UserDataSchema         `bson:"-" json:"owner"`
	Name          *string                `bson:"name,omitempty" json:"name"`
	Ctype         choices.ChatTypeChoice `bson:"ctype" json:"ctype"`
	DirectKey     *string                `bson:"direct_key,omitempty" json:"-"`
	Description   *string                `bson:"description,omitempty" json:"description"`
	UserIDs       []uuid.UUID            `bson:"user_ids" json:"-"`
	UserObjs      []User                 `bson:"-" json:"-"`
	Messages      []Message              `bson:"-" json:"-"`
	LatestMessage *LatestMessageSchema   `bson:"-" json:"latest_message"`
	Users         []UserDataSchema       `bson:"-" json:"users,omitempty"`
}

func (c Chat) Init() Chat {
	c.Owner = c.Owner.Init(c.OwnerObj)
	if len(c.Messages) > 0 {
		m := c.Messages[0]
		lm := LatestMessageSchema{Text: m.Text, Attachments: m.Attachments}
		lm.Sender = lm.Sender.Init(m.SenderObj)
		c.LatestMessage = &lm
	}
	return c
}

func (c Chat) CreateNewChatGroup() Chat {
	c = c.Init()
	users := make([]UserDataSchema, 0, len(c.UserObjs))
	for _, user := range c.UserObjs {
		users = append(users, UserDataSchema{}.Init(user))
	}
	c.Users = users
	return c
}

type Message struct {
	BaseModel   `bson:",inline"`
	SenderID    uuid.UUID      `bson:"sender_id" json:"-"`
	SenderObj   User           `bson:"-" json:"-"`
	Sender      UserDataSchema `bson:"-" json:"sender"`
	ChatID      uuid.UUID      `bson:"chat_id" json:"chat_id"`
	ChatObj     Chat           `bson:"-" json:"-"`
	Text        *string        `bson:"text,omitempty" json:"text"`
	Attachments []Attachment   `bson:"attachments,omitempty" json:"attachments"`
}

func (m Message) Init() Message {
	m.Sender = m.Sender.Init(m.SenderObj)
	if m.Attachments == nil {
		m.Attachments = []Attachment{}
	}
	return m
}
