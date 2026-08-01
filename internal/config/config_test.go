package config

import (
	"os"
	"testing"
)

func TestGetConfigFromEnvWithoutDotEnv(t *testing.T) {
	// Set environment variables for required config fields
	accessSecret := "test-access-secret-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	refreshSecret := "test-refresh-secret-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	t.Setenv("JWT_SECRET_KEY", accessSecret)
	t.Setenv("REFRESH_TOKEN_SECRET_KEY", refreshSecret)
	t.Setenv("MONGODB_URI", "mongodb+srv://user:pass@cluster.mongodb.net/?appName=Cluster0")
	t.Setenv("MONGODB_DATABASE", "forum")

	// Temporarily switch working directory to a dir without .env.local
	tmpDir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get current wd: %v", err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("failed to chdir to tmp: %v", err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg := GetConfig()

	if cfg.JWTSecretKey != accessSecret {
		t.Errorf("expected JWTSecretKey to be set from env, got %q", cfg.JWTSecretKey)
	}
	if cfg.RefreshTokenSecretKey != refreshSecret {
		t.Errorf("expected RefreshTokenSecretKey to be set from env, got %q", cfg.RefreshTokenSecretKey)
	}

	if err := cfg.Validate(); err != nil {
		t.Errorf("expected config validation to pass, got error: %v", err)
	}
}

func validTestConfig() Config {
	return Config{
		AppEnv:                      "development",
		AppHost:                     "127.0.0.1",
		AppPort:                     8000,
		CORSAllowOrigins:            "http://localhost:3000",
		CORSAllowMethods:            "GET,POST,OPTIONS",
		CORSAllowHeaders:            "Authorization,Content-Type",
		CORSMaxAge:                  3600,
		ProxyHeader:                 "X-Forwarded-For",
		MongoURI:                    "mongodb://127.0.0.1:27017",
		MongoDatabase:               "forum_test",
		MongoMinPoolSize:            1,
		MongoMaxPoolSize:            10,
		MongoConnectTimeoutSecs:     10,
		MongoRequestTimeoutSecs:     10,
		MongoFileTimeoutSecs:        60,
		AccessTokenExpireInMinutes:  15,
		RefreshTokenExpireInMinutes: 43200,
		JWTSecretKey:                "test-access-secret-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		RefreshTokenSecretKey:       "test-refresh-secret-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		JWTIssuer:                   "forum-api",
		JWTAudience:                 "forum-client",
		EmailOtpExpireInSeconds:     600,
		OTPMaxAttempts:              5,
		OTPResendCooldownSecs:       60,
		MaxUsersInGroup:             99,
		MaxJSONBodyBytes:            2 * 1024 * 1024,
		HSTSMaxAgeSeconds:           31536000,
		GlobalRateLimitMax:          300,
		GlobalRateLimitWindow:       60,
	}
}

func TestValidateRejectsCORSOriginWithPath(t *testing.T) {
	cfg := validTestConfig()
	cfg.CORSAllowOrigins = "https://example.com/api"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected CORS origin with a path to be rejected")
	}
}

func TestValidateRejectsCORSOriginWithUserInfo(t *testing.T) {
	cfg := validTestConfig()
	cfg.CORSAllowOrigins = "https://user@example.com"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected CORS origin with user info to be rejected")
	}
}

func TestValidateRejectsUnsupportedCORSOriginScheme(t *testing.T) {
	cfg := validTestConfig()
	cfg.CORSAllowOrigins = "javascript://example.com"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected non-HTTP CORS origin to be rejected")
	}
}
