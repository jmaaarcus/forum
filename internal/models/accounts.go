package models

import (
	"fmt"
	"time"

	"github.com/pborman/uuid"
)

type Country struct {
	BaseModel `bson:",inline"`
	Name      string `bson:"name" json:"name" example:"United States"`
	Code      string `bson:"code" json:"code" example:"US"`
}

type Region struct {
	BaseModel `bson:",inline"`
	Name      string    `bson:"name" json:"name" example:"Capital"`
	CountryId uuid.UUID `bson:"country_id" json:"country_id"`
	Country   Country   `bson:"-" json:"-"`
}

type City struct {
	BaseModel  `bson:",inline"`
	Name       string     `bson:"name" json:"name" example:"Washington D.C."`
	RegionId   *uuid.UUID `bson:"region_id,omitempty" json:"-"`
	RegionObj  *Region    `bson:"-" json:"-"`
	Region     *string    `bson:"-" json:"region" example:"Capital"`
	CountryId  uuid.UUID  `bson:"country_id" json:"-"`
	CountryObj Country    `bson:"-" json:"-"`
	Country    string     `bson:"-" json:"country" example:"United States"`
}

func (city City) Init() City {
	if city.RegionObj != nil {
		city.Region = &city.RegionObj.Name
	}
	city.Country = city.CountryObj.Name
	return city
}

type User struct {
	BaseModel       `bson:",inline"`
	FirstName       string      `bson:"first_name" json:"first_name"`
	LastName        string      `bson:"last_name" json:"last_name"`
	Username        string      `bson:"username" json:"username"`
	Email           string      `bson:"email" json:"email,omitempty"`
	Password        string      `bson:"password" json:"-"`
	IsEmailVerified bool        `bson:"is_email_verified" json:"-"`
	IsStaff         bool        `bson:"is_staff" json:"-"`
	TermsAgreement  bool        `bson:"terms_agreement" json:"-"`
	Avatar          *string     `bson:"-" json:"avatar"`
	ProfileAvatar   *Attachment `bson:"profile_avatar,omitempty" json:"avatar_attachment,omitempty"`
	ProfileCover    *Attachment `bson:"profile_cover,omitempty" json:"cover_attachment,omitempty"`
	// Access and Refresh contain SHA-256 token digests, never bearer tokens.
	Access  *string    `bson:"access,omitempty" json:"-"`
	Refresh *string    `bson:"refresh,omitempty" json:"-"`
	Bio     *string    `bson:"bio,omitempty" json:"bio"`
	Dob     *time.Time `bson:"dob,omitempty" json:"dob"`
	CityId  *uuid.UUID `bson:"city_id,omitempty" json:"-"`
	CityObj *City      `bson:"-" json:"-"`
	City    *string    `bson:"-" json:"city"`
}

func (user User) Init() User {
	user.ID = nil
	user.Email = ""
	user.Access = nil
	user.Refresh = nil
	user.Avatar = user.GetAvatarUrl()
	user.City = user.GetCityName()
	return user
}

func (user User) InitPrivate() User {
	user.Access = nil
	user.Refresh = nil
	user.Avatar = user.GetAvatarUrl()
	user.City = user.GetCityName()
	return user
}

func (user User) FullName() string { return fmt.Sprintf("%s %s", user.FirstName, user.LastName) }

func (user User) GetCityName() *string {
	if user.CityObj != nil {
		return &user.CityObj.Name
	}
	return nil
}

func (user User) GetAvatarUrl() *string {
	if user.ProfileAvatar == nil {
		return nil
	}
	url := user.ProfileAvatar.URL()
	if url == "" {
		return nil
	}
	return &url
}

type Otp struct {
	BaseModel `bson:",inline"`
	UserId    uuid.UUID `bson:"user_id" json:"-"`
	CodeHash  string    `bson:"code_hash" json:"-"`
	Attempts  int       `bson:"attempts" json:"-"`
	ExpiresAt time.Time `bson:"expires_at" json:"-"`
}
