package utils

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/go-playground/validator/v10"
	"github.com/pborman/uuid"
)

var customValidator *validator.Validate
var usernamePattern = regexp.MustCompile(`^[a-z0-9._]+$`)

func (e *ErrorResponse) Error() string {
	return e.Message
}

func init() {
	customValidator = validator.New()
	_ = customValidator.RegisterValidation("date", DateValidator)
	_ = customValidator.RegisterValidation("uuid", ValidateUUID)
	_ = customValidator.RegisterValidation("usernames_to_update_validator", DistinctField)
	_ = customValidator.RegisterValidation("username_validator", UsernameValidator)
	_ = customValidator.RegisterValidation("bcrypt_password", BcryptPasswordValidator)
	_ = customValidator.RegisterValidation("display_text", DisplayTextValidator)
	customValidator.RegisterTagNameFunc(func(fld reflect.StructField) string {
		name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
		if name == "-" || name == "" {
			return fld.Name
		}
		return name
	})
}

type CustomValidator struct{}

func (cv *CustomValidator) Validate(value interface{}) *ErrorResponse {
	if err := customValidator.Struct(value); err != nil {
		validationErrors, ok := err.(validator.ValidationErrors)
		if !ok {
			response := RequestErr(ERR_INVALID_ENTRY, "Invalid entry")
			return &response
		}
		return cv.translateValidationErrors(validationErrors)
	}
	return nil
}

func (cv *CustomValidator) translateValidationErrors(errs validator.ValidationErrors) *ErrorResponse {
	errData := make(map[string]string, len(errs))
	for _, fieldErr := range errs {
		errData[fieldErr.Field()] = validationMessage(fieldErr)
	}
	response := RequestErr(ERR_INVALID_ENTRY, "Invalid entry", errData)
	return &response
}

func validationMessage(err validator.FieldError) string {
	switch err.Tag() {
	case "required", "required_if", "required_without", "required_without_all":
		return "This field is required."
	case "email":
		return "Invalid email."
	case "min":
		if isCollectionKind(err.Kind()) {
			return fmt.Sprintf("Must contain at least %s items.", err.Param())
		}
		return fmt.Sprintf("Must contain at least %s characters.", err.Param())
	case "max":
		if isCollectionKind(err.Kind()) {
			return fmt.Sprintf("Must contain at most %s items.", err.Param())
		}
		return fmt.Sprintf("Must contain at most %s characters.", err.Param())
	case "gt":
		return fmt.Sprintf("Must be greater than %s.", err.Param())
	case "eq":
		return fmt.Sprintf("Must equal %s.", err.Param())
	case "oneof":
		return fmt.Sprintf("Must be one of: %s.", err.Param())
	case "date":
		return "Must be an RFC3339 date-time."
	case "uuid":
		return "Invalid UUID."
	case "usernames_to_update_validator":
		return "A username cannot be added and removed in the same request."
	case "username_validator":
		return "Use only lowercase letters, numbers, dots, and underscores."
	case "bcrypt_password":
		return "Password must not exceed 72 UTF-8 bytes or contain null characters."
	case "display_text":
		return "Must not contain control or bidirectional formatting characters."
	default:
		return "Invalid value."
	}
}

func isCollectionKind(kind reflect.Kind) bool {
	return kind == reflect.Array || kind == reflect.Slice || kind == reflect.Map
}

func Validator() *CustomValidator {
	return &CustomValidator{}
}

func DateValidator(fl validator.FieldLevel) bool {
	_, err := time.Parse(time.RFC3339, fl.Field().String())
	return err == nil
}

func ValidateUUID(fl validator.FieldLevel) bool {
	value, ok := fl.Field().Interface().(string)
	if !ok {
		return false
	}
	return uuid.Parse(value) != nil
}

func DistinctField(fl validator.FieldLevel) bool {
	removeField := fl.Field()
	for removeField.Kind() == reflect.Pointer {
		if removeField.IsNil() {
			return true
		}
		removeField = removeField.Elem()
	}
	if removeField.Kind() != reflect.Slice {
		return false
	}

	addField := fl.Parent().FieldByName("UsernamesToAdd")
	if !addField.IsValid() {
		return false
	}
	for addField.Kind() == reflect.Pointer {
		if addField.IsNil() {
			return true
		}
		addField = addField.Elem()
	}
	if addField.Kind() != reflect.Slice {
		return false
	}

	removed := make(map[string]struct{}, removeField.Len())
	for i := 0; i < removeField.Len(); i++ {
		value, ok := removeField.Index(i).Interface().(string)
		if !ok {
			return false
		}
		removed[strings.ToLower(strings.TrimSpace(value))] = struct{}{}
	}
	for i := 0; i < addField.Len(); i++ {
		value, ok := addField.Index(i).Interface().(string)
		if !ok {
			return false
		}
		if _, found := removed[strings.ToLower(strings.TrimSpace(value))]; found {
			return false
		}
	}
	return true
}

func UsernameValidator(fl validator.FieldLevel) bool {
	value, ok := fl.Field().Interface().(string)
	if !ok {
		return false
	}
	return usernamePattern.MatchString(value)
}

func BcryptPasswordValidator(fl validator.FieldLevel) bool {
	value, ok := fl.Field().Interface().(string)
	if !ok {
		return false
	}
	return len([]byte(value)) <= 72 && !strings.ContainsRune(value, '\x00')
}

func DisplayTextValidator(fl validator.FieldLevel) bool {
	field := fl.Field()
	for field.Kind() == reflect.Pointer {
		if field.IsNil() {
			return false
		}
		field = field.Elem()
	}
	if field.Kind() != reflect.String {
		return false
	}
	value := field.String()
	if value == "" || value != strings.TrimSpace(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}
