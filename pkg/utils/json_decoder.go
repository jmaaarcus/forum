package utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
)

const maxJSONBodySize = 10 << 20

func DecodeJSONBody(c *fiber.Ctx, dst interface{}) (int, *ErrorResponse) {
	mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	if err != nil || mediaType != fiber.MIMEApplicationJSON {
		errData := RequestErr(ERR_INVALID_REQUEST, "Content-Type header is not application/json")
		return http.StatusUnsupportedMediaType, &errData
	}

	body := c.Body()
	if len(body) > maxJSONBodySize {
		errData := RequestErr(ERR_INVALID_REQUEST, "Request body must not be larger than 10MB")
		return http.StatusRequestEntityTooLarge, &errData
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()

	err = dec.Decode(dst)
	msg := "Invalid Entry"
	fieldErrors := make(map[string]string)
	statusCode := http.StatusUnprocessableEntity
	if err != nil {
		var syntaxError *json.SyntaxError
		var unmarshalTypeError *json.UnmarshalTypeError
		errStr := err.Error()
		switch {
		case errors.As(err, &syntaxError):
			statusCode = http.StatusBadRequest
			msg = fmt.Sprintf("Request body contains badly-formed JSON (at position %d)", syntaxError.Offset)
		case errors.Is(err, io.ErrUnexpectedEOF):
			statusCode = http.StatusBadRequest
			msg = "Request body contains badly-formed JSON"
		case errors.As(err, &unmarshalTypeError):
			fieldName := unmarshalTypeError.Field
			if fieldName == "" {
				fieldName = "body"
			}
			fieldErrors[fieldName] = "Invalid format"
		case strings.HasPrefix(errStr, "json: unknown field "):
			fieldName := strings.Trim(strings.TrimPrefix(errStr, "json: unknown field "), "\"")
			fieldErrors[fieldName] = "Unknown field"
		case errors.Is(err, io.EOF):
			statusCode = http.StatusBadRequest
			msg = "Request body must not be empty"
		default:
			statusCode = http.StatusBadRequest
			msg = "Invalid request"
		}
		errData := RequestErr(ERR_INVALID_REQUEST, msg)
		if len(fieldErrors) > 0 {
			errData.Data = &fieldErrors
		}
		return statusCode, &errData
	}

	if err = dec.Decode(&struct{}{}); err != io.EOF {
		errData := RequestErr(ERR_INVALID_REQUEST, "Request body must only contain a single JSON object")
		return http.StatusBadRequest, &errData
	}
	return http.StatusOK, nil
}

func ValidateRequest(c *fiber.Ctx, data interface{}) (*int, *ErrorResponse) {
	if errCode, errData := DecodeJSONBody(c, data); errData != nil {
		return &errCode, errData
	}
	if errData := Validator().Validate(data); errData != nil {
		errCode := http.StatusUnprocessableEntity
		return &errCode, errData
	}
	return nil, nil
}
