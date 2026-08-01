package utils

import (
	cryptorand "crypto/rand"
	"math/big"

	"github.com/pborman/uuid"
	"golang.org/x/crypto/bcrypt"
)

func GetRandomString(length int) string {
	if length <= 0 {
		return ""
	}
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	result := make([]byte, length)
	limit := big.NewInt(int64(len(charset)))
	for i := range result {
		n, err := cryptorand.Int(cryptorand.Reader, limit)
		if err != nil {
			// crypto/rand failures indicate a broken runtime entropy source.
			panic(err)
		}
		result[i] = charset[n.Int64()]
	}
	return string(result)
}

func GetRandomInt(size int) uint32 {
	if size <= 0 || size > 9 {
		return 0
	}
	min := intPow(10, size-1)
	span := intPow(10, size) - min
	n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(span)))
	if err != nil {
		panic(err)
	}
	return uint32(min + int(n.Int64()))
}

func intPow(base, exponent int) int {
	result := 1
	for i := 0; i < exponent; i++ {
		result *= base
	}
	return result
}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func CheckPasswordHash(password, hash string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func ParseUUID(input string) (*uuid.UUID, *ErrorResponse) {
	uuidVal := uuid.Parse(input)
	if uuidVal == nil {
		errData := RequestErr(ERR_INVALID_VALUE, "Invalid UUID")
		return nil, &errData
	}
	return &uuidVal, nil
}
