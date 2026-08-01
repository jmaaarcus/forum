package models

import (
	"time"

	"github.com/pborman/uuid"
)

type BaseModel struct {
	ID        uuid.UUID `bson:"_id" json:"id,omitempty" example:"d10dde64-a242-4ed0-bd75-4c759644b3a6"`
	CreatedAt time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt time.Time `bson:"updated_at" json:"updated_at"`
}

func NewBaseModel() BaseModel {
	now := time.Now().UTC()
	return BaseModel{ID: uuid.Parse(uuid.New()), CreatedAt: now, UpdatedAt: now}
}

func (b *BaseModel) Ensure() {
	now := time.Now().UTC()
	if b.ID == nil {
		b.ID = uuid.Parse(uuid.New())
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
}

type UserDataSchema struct {
	Name             string      `json:"name" example:"Donald Trump"`
	Username         string      `json:"username" example:"donald.trump"`
	Avatar           *string     `json:"avatar"`
	AvatarAttachment *Attachment `json:"avatar_attachment,omitempty"`
}

func (user UserDataSchema) Init(userObj User) UserDataSchema {
	user.Name = userObj.FullName()
	user.Username = userObj.Username
	user.Avatar = userObj.GetAvatarUrl()
	user.AvatarAttachment = userObj.ProfileAvatar
	return user
}
