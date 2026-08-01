package schemas

import (
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/pborman/uuid"
)

type MessageCreateSchema struct {
	ChatID   *uuid.UUID `json:"chat_id" validate:"omitempty"`
	Username *string    `json:"username,omitempty" validate:"required_without=ChatID"`
	Text     *string    `json:"text" validate:"required,min=1,max=100000"`
}

type MessageUpdateSchema struct {
	Text string `json:"text" validate:"required,min=1,max=100000"`
}

type MessagesResponseDataSchema struct {
	PaginatedResponseDataSchema
	Items []models.Message `json:"items"`
}

func (data MessagesResponseDataSchema) Init() MessagesResponseDataSchema {
	for i := range data.Items {
		data.Items[i] = data.Items[i].Init()
	}
	return data
}

type MessagesSchema struct {
	Chat     models.Chat                `json:"chat"`
	Messages MessagesResponseDataSchema `json:"messages"`
	Users    []models.UserDataSchema    `json:"users"`
}

func (data MessagesSchema) Init() MessagesSchema {
	chat := data.Chat.CreateNewChatGroup()
	data.Users = chat.Users
	chat.Users = nil
	data.Chat = chat
	return data
}

type GroupChatInputSchema struct {
	Name              *string   `json:"name" validate:"omitempty,max=100,display_text"`
	Description       *string   `json:"description" validate:"omitempty,max=1000"`
	UsernamesToAdd    *[]string `json:"usernames_to_add" validate:"omitempty,min=1,max=99"`
	UsernamesToRemove *[]string `json:"usernames_to_remove" validate:"omitempty,min=1,max=99,usernames_to_update_validator"`
}

type GroupChatCreateSchema struct {
	Name           string   `json:"name" validate:"required,max=100,display_text"`
	Description    *string  `json:"description" validate:"omitempty,max=1000"`
	UsernamesToAdd []string `json:"usernames_to_add" validate:"required,min=1,max=99"`
}

type ChatsResponseDataSchema struct {
	PaginatedResponseDataSchema
	Items []models.Chat `json:"chats"`
}

func (data ChatsResponseDataSchema) Init() ChatsResponseDataSchema {
	for i := range data.Items {
		data.Items[i] = data.Items[i].Init()
	}
	return data
}

type ChatsResponseSchema struct {
	ResponseSchema
	Data ChatsResponseDataSchema `json:"data"`
}

type MessageCreateResponseSchema struct {
	ResponseSchema
	Data models.Message `json:"data"`
}

type ChatResponseSchema struct {
	ResponseSchema
	Data MessagesSchema `json:"data"`
}

type GroupChatInputResponseSchema struct {
	ResponseSchema
	Data models.Chat `json:"data"`
}
