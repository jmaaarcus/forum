package utils

import "testing"

type uuidValidationInput struct {
	ID string `json:"id" validate:"uuid"`
}

func TestUUIDValidator(t *testing.T) {
	valid := uuidValidationInput{ID: "550e8400-e29b-41d4-a716-446655440000"}
	if errData := Validator().Validate(valid); errData != nil {
		t.Fatalf("valid UUID rejected: %v", errData)
	}

	invalid := uuidValidationInput{ID: "not-a-uuid"}
	if errData := Validator().Validate(invalid); errData == nil {
		t.Fatal("invalid UUID accepted")
	}
}
