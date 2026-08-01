package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	cfg                         = config.GetConfig()
	AccessTokenExpireInMinutes  = cfg.AccessTokenExpireInMinutes
	RefreshTokenExpireInMinutes = cfg.RefreshTokenExpireInMinutes
	JWTSecretKey                = []byte(cfg.JWTSecretKey)
	RefreshTokenSecretKey       = []byte(cfg.RefreshTokenSecretKey)
)

const tokenClockLeeway = 30 * time.Second

type AccessTokenPayload struct {
	UserID    uuid.UUID `json:"user_id"`
	Username  string    `json:"username"`
	TokenType string    `json:"token_type"`
	jwt.RegisteredClaims
}

type RefreshTokenPayload struct {
	TokenType string `json:"token_type"`
	jwt.RegisteredClaims
}

func TokenDigest(token string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(digest[:])
}

// PrivacyDigest creates a stable, non-reversible keyed identifier for values
// such as IP addresses. A keyed HMAC prevents offline enumeration if the view
// collection is ever exposed.
func PrivacyDigest(value string) string {
	mac := hmac.New(sha256.New, RefreshTokenSecretKey)
	_, _ = mac.Write([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(mac.Sum(nil))
}

func registeredClaims(subject, tokenID string, lifetime time.Duration) jwt.RegisteredClaims {
	now := time.Now().UTC()
	return jwt.RegisteredClaims{
		Issuer:    cfg.JWTIssuer,
		Subject:   subject,
		Audience:  jwt.ClaimStrings{cfg.JWTAudience},
		ExpiresAt: jwt.NewNumericDate(now.Add(lifetime)),
		NotBefore: jwt.NewNumericDate(now.Add(-tokenClockLeeway)),
		IssuedAt:  jwt.NewNumericDate(now),
		ID:        tokenID,
	}
}

func GenerateAccessToken(userID uuid.UUID, username string) (string, error) {
	claims := AccessTokenPayload{
		UserID:           userID,
		Username:         username,
		TokenType:        "access",
		RegisteredClaims: registeredClaims(userID.String(), utils.GetRandomString(32), time.Duration(AccessTokenExpireInMinutes)*time.Minute),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString(JWTSecretKey)
}

func GenerateRefreshToken() (string, error) {
	claims := RefreshTokenPayload{
		TokenType:        "refresh",
		RegisteredClaims: registeredClaims("refresh", utils.GetRandomString(48), time.Duration(RefreshTokenExpireInMinutes)*time.Minute),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString(RefreshTokenSecretKey)
}

func accessParseOptions() []jwt.ParserOption {
	return []jwt.ParserOption{
		jwt.WithValidMethods([]string{jwt.SigningMethodHS512.Alg()}),
		jwt.WithIssuer(cfg.JWTIssuer),
		jwt.WithAudience(cfg.JWTAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(tokenClockLeeway),
	}
}

func DecodeAccessToken(token string, db *database.DB) (*models.User, *string) {
	claims := &AccessTokenPayload{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (interface{}, error) {
		if t.Method.Alg() != jwt.SigningMethodHS512.Alg() {
			return nil, errors.New("unexpected signing method")
		}
		return JWTSecretKey, nil
	}, accessParseOptions()...)
	msg := "Auth token is invalid or expired"
	if err != nil || !parsed.Valid || claims.TokenType != "access" || claims.UserID == nil || claims.Subject != claims.UserID.String() {
		return nil, &msg
	}

	ctx, cancel := db.Context()
	defer cancel()
	var user models.User
	if db.FindOne(ctx, database.Users, bson.M{"_id": claims.UserID, "access": TokenDigest(token)}, &user) != nil {
		return nil, &msg
	}
	if user.CityId != nil {
		var city models.City
		if db.FindOne(ctx, database.Cities, bson.M{"_id": *user.CityId}, &city) == nil {
			user.CityObj = &city
		}
	}
	return &user, nil
}

func DecodeRefreshToken(token string) bool {
	claims := &RefreshTokenPayload{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (interface{}, error) {
		if t.Method.Alg() != jwt.SigningMethodHS512.Alg() {
			return nil, errors.New("unexpected signing method")
		}
		return RefreshTokenSecretKey, nil
	}, accessParseOptions()...)
	return err == nil && parsed.Valid && claims.TokenType == "refresh" && claims.Subject == "refresh"
}
