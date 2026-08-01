package middleware

import "github.com/jmaaarcus/forum/internal/schemas"

func OKResponse(message string) schemas.ResponseSchema {
	return schemas.ResponseSchema{Status: "success", Message: message}
}
