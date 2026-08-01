package schemas

import (
	"time"

	"github.com/jmaaarcus/forum/internal/models"
	"github.com/pborman/uuid"
)

type ProfileUpdateSchema struct {
	FirstName *string    `json:"first_name" validate:"omitempty,min=2,max=50,display_text" example:"Donald"`
	LastName  *string    `json:"last_name" validate:"omitempty,min=2,max=50,display_text" example:"Trump"`
	Bio       *string    `json:"bio" validate:"omitempty,max=200" example:"Mathematics enthusiast"`
	Dob       *time.Time `json:"dob" validate:"omitempty" example:"2001-01-16T00:00:00Z"`
	CityID    *uuid.UUID `json:"city_id" validate:"omitempty" example:"d10dde64-a242-4ed0-bd75-4c759644b3a6"`
}

func (p ProfileUpdateSchema) SetValues(user *models.User) *models.User {
	if p.FirstName != nil {
		user.FirstName = *p.FirstName
	}
	if p.LastName != nil {
		user.LastName = *p.LastName
	}
	if p.Bio != nil {
		user.Bio = p.Bio
	}
	if p.Dob != nil {
		user.Dob = p.Dob
	}
	return user
}

type DeleteUserSchema struct {
	Password string `json:"password" validate:"required,bcrypt_password" example:"password"`
}

type CitiesResponseSchema struct {
	ResponseSchema
	Data []models.City `json:"data"`
}

func (data CitiesResponseSchema) Init() CitiesResponseSchema {
	for i := range data.Data {
		data.Data[i] = data.Data[i].Init()
	}
	return data
}

type ProfilesResponseDataSchema struct {
	PaginatedResponseDataSchema
	Items []models.User `json:"users"`
}

func (data ProfilesResponseDataSchema) Init() ProfilesResponseDataSchema {
	for i := range data.Items {
		data.Items[i] = data.Items[i].Init()
	}
	return data
}

type ProfilesResponseSchema struct {
	ResponseSchema
	Data ProfilesResponseDataSchema `json:"data"`
}

type ProfileResponseSchema struct {
	ResponseSchema
	Data models.User `json:"data"`
}
