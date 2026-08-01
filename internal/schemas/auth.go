package schemas

/* tested RegExps
Name: ^[\\w'\\-,.][^0-9_!¡?÷?¿/\\\\+=@#$%ˆ&*(){}|~<>;:[\\]]{1,}$
Password: ^(?=(.*[a-z]){3,})(?=(.*[A-Z]){3,})(?=(.*[0-9]){3,})(?=(.*[!@#$%^&*()\\-__+.]){3,}).{15,50}$
*/

type SignUpUser struct {
	FirstName      string `json:"first_name" validate:"required,min=2,max=50,display_text" example:"Donald"`
	LastName       string `json:"last_name" validate:"required,min=2,max=50,display_text" example:"Trump"`
	Username       string `json:"username" validate:"required,min=3,max=30,username_validator" example:"donald.trump47"`
	Email          string `json:"email" validate:"required,min=5,max=254,email" example:"donaldtrumpthe47th@gmail.com"`
	Password       string `json:"password" validate:"required,min=15,max=50,bcrypt_password" example:"!x?gOaW94_4,vSS@Q"`
	TermsAgreement bool   `json:"terms_agreement" validate:"eq=true"`
}

type EmailRequestSchema struct {
	Email string `json:"email" validate:"required,min=5,max=254,email" example:"donaldtrumpthe47th@gmail.com"`
}

type VerifyEmailRequestSchema struct {
	EmailRequestSchema
	Otp uint32 `json:"otp" validate:"required" example:"123456"`
}

type SetNewPasswordSchema struct {
	VerifyEmailRequestSchema
	Password string `json:"password" validate:"required,min=15,max=50,bcrypt_password" example:"h@6c$9W{AD?18s#"`
}

type SignInSchema struct {
	Email    string `json:"email" validate:"required,email" example:"donaldtrumpthe47th@gmail.com"`
	Password string `json:"password" validate:"required,bcrypt_password" example:"password"`
}

type RefreshTokenSchema struct {
	Refresh string `json:"refresh" validate:"required" example:"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJpZCI6InNpbXBsZWlkIiwiZXhwIjoxMjU3ODk0MzAwfQ.Ys_jP70xdxch32hFECfJQuvpvU5_IiTIN2pJJv68EqQ"`
}

// RESPONSE BODY SCHEMAS
type SignUpResponseDataSchema struct {
	Email                string `json:"email"`
	VerificationRequired bool   `json:"verification_required"`
	Access               string `json:"access,omitempty"`
	Refresh              string `json:"refresh,omitempty"`
}

type SignUpResponseSchema struct {
	ResponseSchema
	Data SignUpResponseDataSchema `json:"data"`
}

type AuthCapabilitiesDataSchema struct {
	EmailAuthEnabled     bool `json:"email_auth_enabled"`
	VerificationRequired bool `json:"verification_required"`
	PasswordResetEnabled bool `json:"password_reset_enabled"`
}

type AuthCapabilitiesResponseSchema struct {
	ResponseSchema
	Data AuthCapabilitiesDataSchema `json:"data"`
}

type TokensResponseSchema struct {
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
}

type SignInResponseSchema struct {
	ResponseSchema
	Data TokensResponseSchema `json:"data"`
}
