package schemas

import (
	"github.com/jmaaarcus/forum/internal/models"
)

type ResponseSchema struct {
	Status  string `json:"status" example:"success"`
	Message string `json:"message" example:"Data fetched/created/updated/deleted"`
}

type PaginatedResponseDataSchema struct {
	PerPage      uint  `json:"per_page" example:"50"`
	CurrentPage  uint  `json:"current_page" example:"1"`
	LastPage     uint  `json:"last_page" example:"10"`
	TotalItems   uint  `json:"total_items" example:"500"`
	From         uint  `json:"from" example:"1"`
	To           uint  `json:"to" example:"50"`
	NextPage     *uint `json:"next_page" example:"2"`
	PreviousPage *uint `json:"previous_page" example:"1"`
	HasNext      bool  `json:"has_next" example:"true"`
	HasPrevious  bool  `json:"has_previous" example:"false"`
}

type UserDataSchema struct {
	Name     string  `json:"name" example:"Donald Trump"`
	Username string  `json:"username" example:"donald-trump"`
	Avatar   *string `json:"avatar" example:"https://avatar.iran.liara.run/public"`
}

func (user UserDataSchema) Init(userObj models.User) UserDataSchema {
	user.Name = userObj.FullName()
	user.Username = userObj.Username
	user.Avatar = userObj.GetAvatarUrl()
	return user
}
