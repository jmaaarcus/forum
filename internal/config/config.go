package config

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	// Application.
	AppEnv  string `mapstructure:"APP_ENV"`
	AppHost string `mapstructure:"APP_HOST"`
	AppPort int    `mapstructure:"APP_PORT"`

	// Cross-origin resource sharing.
	CORSAllowOrigins     string `mapstructure:"CORS_ALLOW_ORIGINS"`
	CORSAllowMethods     string `mapstructure:"CORS_ALLOW_METHODS"`
	CORSAllowHeaders     string `mapstructure:"CORS_ALLOW_HEADERS"`
	CORSExposeHeaders    string `mapstructure:"CORS_EXPOSE_HEADERS"`
	CORSAllowCredentials bool   `mapstructure:"CORS_ALLOW_CREDENTIALS"`
	CORSMaxAge           int    `mapstructure:"CORS_MAX_AGE"`

	// Reverse-proxy trust. Disabled by default so clients cannot spoof their IP
	// through X-Forwarded-For. Enable only behind a known proxy and list its CIDRs.
	TrustProxyHeaders bool   `mapstructure:"TRUST_PROXY_HEADERS"`
	TrustedProxyCIDRs string `mapstructure:"TRUSTED_PROXY_CIDRS"`
	ProxyHeader       string `mapstructure:"PROXY_HEADER"`

	// MongoDB.
	MongoURI                string `mapstructure:"MONGODB_URI"`
	MongoDatabase           string `mapstructure:"MONGODB_DATABASE"`
	MongoMinPoolSize        uint64 `mapstructure:"MONGODB_MIN_POOL_SIZE"`
	MongoMaxPoolSize        uint64 `mapstructure:"MONGODB_MAX_POOL_SIZE"`
	MongoConnectTimeoutSecs int    `mapstructure:"MONGODB_CONNECT_TIMEOUT_SECONDS"`
	MongoRequestTimeoutSecs int    `mapstructure:"MONGODB_REQUEST_TIMEOUT_SECONDS"`
	MongoFileTimeoutSecs    int    `mapstructure:"MONGODB_FILE_TIMEOUT_SECONDS"`
	MongoRequireTLS         bool   `mapstructure:"MONGODB_REQUIRE_TLS"`

	// Authentication.
	AccessTokenExpireInMinutes  int    `mapstructure:"ACCESS_TOKEN_EXPIRE_IN_MINUTES"`
	RefreshTokenExpireInMinutes int    `mapstructure:"REFRESH_TOKEN_EXPIRE_IN_MINUTES"`
	JWTSecretKey                string `mapstructure:"JWT_SECRET_KEY"`
	RefreshTokenSecretKey       string `mapstructure:"REFRESH_TOKEN_SECRET_KEY"`
	JWTIssuer                   string `mapstructure:"JWT_ISSUER"`
	JWTAudience                 string `mapstructure:"JWT_AUDIENCE"`

	// Optional email verification/password reset.
	EmailAuthEnabled        bool   `mapstructure:"EMAIL_AUTH_ENABLED"`
	EmailOtpExpireInSeconds int64  `mapstructure:"EMAIL_OTP_EXPIRE_IN_SECONDS"`
	OTPMaxAttempts          int    `mapstructure:"OTP_MAX_ATTEMPTS"`
	OTPResendCooldownSecs   int64  `mapstructure:"OTP_RESEND_COOLDOWN_SECONDS"`
	MailSenderEmail         string `mapstructure:"MAIL_SENDER_EMAIL"`
	MailSenderPassword      string `mapstructure:"MAIL_SENDER_PASSWORD"`
	MailSenderHost          string `mapstructure:"MAIL_SENDER_HOST"`
	MailSenderPort          int    `mapstructure:"MAIL_SENDER_PORT"`

	// API limits and response security.
	MaxUsersInGroup       int `mapstructure:"MAX_USERS_IN_GROUP"`
	MaxJSONBodyBytes      int `mapstructure:"MAX_JSON_BODY_BYTES"`
	HSTSMaxAgeSeconds     int `mapstructure:"HSTS_MAX_AGE_SECONDS"`
	GlobalRateLimitMax    int `mapstructure:"GLOBAL_RATE_LIMIT_MAX"`
	GlobalRateLimitWindow int `mapstructure:"GLOBAL_RATE_LIMIT_WINDOW_SECONDS"`
}

// GetConfig loads environment variables and, when present, .env.local.
func GetConfig(_ ...bool) Config {
	v := viper.New()
	v.SetConfigType("env")
	v.AutomaticEnv()

	t := reflect.TypeOf(Config{})
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("mapstructure")
		if tag != "" && tag != "-" {
			_ = v.BindEnv(tag)
		}
	}

	v.SetDefault("APP_ENV", "development")
	v.SetDefault("APP_HOST", "127.0.0.1")
	v.SetDefault("APP_PORT", 8000)
	v.SetDefault("CORS_ALLOW_ORIGINS", "http://localhost:3000")
	v.SetDefault("CORS_ALLOW_METHODS", "GET,HEAD,POST,PUT,PATCH,DELETE,OPTIONS")
	v.SetDefault("CORS_ALLOW_HEADERS", "Authorization,Content-Type,X-Request-ID")
	v.SetDefault("CORS_EXPOSE_HEADERS", "Link,X-Page,X-Per-Page,X-Total-Count,X-Total-Pages,X-Request-ID")
	v.SetDefault("CORS_ALLOW_CREDENTIALS", false)
	v.SetDefault("CORS_MAX_AGE", 3600)
	v.SetDefault("TRUST_PROXY_HEADERS", false)
	v.SetDefault("TRUSTED_PROXY_CIDRS", "")
	v.SetDefault("PROXY_HEADER", "X-Forwarded-For")
	v.SetDefault("MONGODB_URI", "mongodb://127.0.0.1:27017")
	v.SetDefault("MONGODB_DATABASE", "forum")
	v.SetDefault("MONGODB_MIN_POOL_SIZE", 2)
	v.SetDefault("MONGODB_MAX_POOL_SIZE", 100)
	v.SetDefault("MONGODB_CONNECT_TIMEOUT_SECONDS", 10)
	v.SetDefault("MONGODB_REQUEST_TIMEOUT_SECONDS", 10)
	v.SetDefault("MONGODB_FILE_TIMEOUT_SECONDS", 300)
	v.SetDefault("MONGODB_REQUIRE_TLS", false)
	v.SetDefault("ACCESS_TOKEN_EXPIRE_IN_MINUTES", 15)
	v.SetDefault("REFRESH_TOKEN_EXPIRE_IN_MINUTES", 43200)
	v.SetDefault("JWT_ISSUER", "forum-api")
	v.SetDefault("JWT_AUDIENCE", "forum-client")
	v.SetDefault("EMAIL_AUTH_ENABLED", false)
	v.SetDefault("EMAIL_OTP_EXPIRE_IN_SECONDS", 600)
	v.SetDefault("OTP_MAX_ATTEMPTS", 5)
	v.SetDefault("OTP_RESEND_COOLDOWN_SECONDS", 60)
	v.SetDefault("MAX_USERS_IN_GROUP", 99)
	v.SetDefault("MAX_JSON_BODY_BYTES", 2*1024*1024)
	v.SetDefault("HSTS_MAX_AGE_SECONDS", 31536000)
	v.SetDefault("GLOBAL_RATE_LIMIT_MAX", 300)
	v.SetDefault("GLOBAL_RATE_LIMIT_WINDOW_SECONDS", 60)

	if err := readDotEnvConfig(v, ".env.local"); err != nil {
		panic(fmt.Errorf("read configuration: %w", err))
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		panic(fmt.Errorf("unmarshal configuration: %w", err))
	}
	return cfg
}

func readDotEnvConfig(v *viper.Viper, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cleaned, err := sanitizeDotEnv(data)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(cleaned)) == 0 {
		return nil
	}
	return v.ReadConfig(bytes.NewReader(cleaned))
}

func sanitizeDotEnv(data []byte) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 1024), 1024*1024)
	var cleaned strings.Builder
	firstLine := true
	for scanner.Scan() {
		line := scanner.Text()
		if firstLine {
			line = strings.TrimPrefix(line, "\uFEFF")
			firstLine = false
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		cleaned.WriteString(line)
		cleaned.WriteByte('\n')
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return []byte(cleaned.String()), nil
}

func normalizeCommaSeparated(value string) string {
	parts := strings.Split(value, ",")
	normalized := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		normalized = append(normalized, part)
	}
	return strings.Join(normalized, ",")
}

func (cfg Config) EffectiveCORSAllowOrigins() string {
	return normalizeCommaSeparated(cfg.CORSAllowOrigins)
}
func (cfg Config) EffectiveCORSAllowMethods() string {
	return normalizeCommaSeparated(cfg.CORSAllowMethods)
}
func (cfg Config) EffectiveCORSAllowHeaders() string {
	return normalizeCommaSeparated(cfg.CORSAllowHeaders)
}
func (cfg Config) EffectiveCORSExposeHeaders() string {
	return normalizeCommaSeparated(cfg.CORSExposeHeaders)
}
func (cfg Config) TrustedProxies() []string {
	value := normalizeCommaSeparated(cfg.TrustedProxyCIDRs)
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}

func isProduction(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "production")
}

func looksLikePlaceholder(secret string) bool {
	value := strings.ToLower(strings.TrimSpace(secret))
	return value == "" || strings.Contains(value, "replace-with") || strings.Contains(value, "change-before-production") || strings.Contains(value, "your-secret")
}

var mongoDatabasePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func mongoURIUsesTLS(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "mongodb+srv") {
		return true
	}
	query := u.Query()
	for _, key := range []string{"tls", "ssl"} {
		if value := query.Get(key); value != "" {
			enabled, _ := strconv.ParseBool(value)
			if enabled {
				return true
			}
		}
	}
	return false
}

func (cfg Config) Validate() error {
	required := []struct {
		key   string
		value string
	}{
		{key: "MONGODB_URI", value: cfg.MongoURI},
		{key: "MONGODB_DATABASE", value: cfg.MongoDatabase},
		{key: "JWT_SECRET_KEY", value: cfg.JWTSecretKey},
		{key: "REFRESH_TOKEN_SECRET_KEY", value: cfg.RefreshTokenSecretKey},
		{key: "JWT_ISSUER", value: cfg.JWTIssuer},
		{key: "JWT_AUDIENCE", value: cfg.JWTAudience},
	}
	missing := make([]string, 0)
	for _, item := range required {
		if strings.TrimSpace(item.value) == "" {
			missing = append(missing, item.key)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required configuration: %s", strings.Join(missing, ", "))
	}
	minSecretLength := 32
	if isProduction(cfg.AppEnv) {
		minSecretLength = 48
	}
	if len(cfg.JWTSecretKey) < minSecretLength {
		return fmt.Errorf("JWT_SECRET_KEY must contain at least %d characters", minSecretLength)
	}
	if len(cfg.RefreshTokenSecretKey) < minSecretLength {
		return fmt.Errorf("REFRESH_TOKEN_SECRET_KEY must contain at least %d characters", minSecretLength)
	}
	if strings.TrimSpace(cfg.JWTSecretKey) != cfg.JWTSecretKey || strings.TrimSpace(cfg.RefreshTokenSecretKey) != cfg.RefreshTokenSecretKey {
		return fmt.Errorf("token secrets must not contain leading or trailing whitespace")
	}
	if cfg.JWTSecretKey == cfg.RefreshTokenSecretKey {
		return fmt.Errorf("JWT_SECRET_KEY and REFRESH_TOKEN_SECRET_KEY must be different")
	}
	if strings.ContainsAny(cfg.JWTIssuer, "\r\n") || strings.ContainsAny(cfg.JWTAudience, "\r\n") {
		return fmt.Errorf("JWT issuer and audience contain invalid characters")
	}
	if isProduction(cfg.AppEnv) && (looksLikePlaceholder(cfg.JWTSecretKey) || looksLikePlaceholder(cfg.RefreshTokenSecretKey)) {
		return fmt.Errorf("production token secrets cannot use placeholder values")
	}
	allowedEnvironments := map[string]struct{}{"development": {}, "staging": {}, "production": {}}
	if _, ok := allowedEnvironments[strings.ToLower(strings.TrimSpace(cfg.AppEnv))]; !ok {
		return fmt.Errorf("APP_ENV must be development, staging, or production")
	}
	if cfg.AppPort < 1 || cfg.AppPort > 65535 {
		return fmt.Errorf("APP_PORT must be between 1 and 65535")
	}
	if host := strings.TrimSpace(cfg.AppHost); host == "" || (host != "localhost" && net.ParseIP(host) == nil) {
		return fmt.Errorf("APP_HOST must be localhost or an IP address")
	}
	mongoURL, mongoErr := url.Parse(cfg.MongoURI)
	if mongoErr != nil || (mongoURL.Scheme != "mongodb" && mongoURL.Scheme != "mongodb+srv") || mongoURL.Host == "" {
		return fmt.Errorf("MONGODB_URI must be a valid MongoDB connection URI")
	}
	if cfg.MongoMinPoolSize > cfg.MongoMaxPoolSize {
		return fmt.Errorf("MONGODB_MIN_POOL_SIZE cannot exceed MONGODB_MAX_POOL_SIZE")
	}
	if cfg.MongoMaxPoolSize < 1 || cfg.MongoMaxPoolSize > 1000 {
		return fmt.Errorf("MONGODB_MAX_POOL_SIZE must be between 1 and 1000")
	}
	if cfg.MongoConnectTimeoutSecs < 1 || cfg.MongoConnectTimeoutSecs > 120 {
		return fmt.Errorf("MONGODB_CONNECT_TIMEOUT_SECONDS must be between 1 and 120")
	}
	if cfg.MongoRequestTimeoutSecs < 1 || cfg.MongoRequestTimeoutSecs > 120 {
		return fmt.Errorf("MONGODB_REQUEST_TIMEOUT_SECONDS must be between 1 and 120")
	}
	if cfg.MongoFileTimeoutSecs < 30 || cfg.MongoFileTimeoutSecs > 1800 {
		return fmt.Errorf("MONGODB_FILE_TIMEOUT_SECONDS must be between 30 and 1800")
	}
	if cfg.MongoRequireTLS && !mongoURIUsesTLS(cfg.MongoURI) {
		return fmt.Errorf("MONGODB_REQUIRE_TLS=true requires mongodb+srv or tls=true in MONGODB_URI")
	}
	if isProduction(cfg.AppEnv) && !mongoURIUsesTLS(cfg.MongoURI) {
		return fmt.Errorf("production MongoDB connections must use TLS")
	}
	if !mongoDatabasePattern.MatchString(cfg.MongoDatabase) {
		return fmt.Errorf("MONGODB_DATABASE may contain only letters, numbers, underscores, and hyphens")
	}
	if cfg.AccessTokenExpireInMinutes < 1 || cfg.AccessTokenExpireInMinutes > 1440 {
		return fmt.Errorf("ACCESS_TOKEN_EXPIRE_IN_MINUTES must be between 1 and 1440")
	}
	if cfg.RefreshTokenExpireInMinutes < 10 || cfg.RefreshTokenExpireInMinutes > 525600 {
		return fmt.Errorf("REFRESH_TOKEN_EXPIRE_IN_MINUTES must be between 10 and 525600")
	}
	if cfg.EmailAuthEnabled {
		if cfg.EmailOtpExpireInSeconds < 60 || cfg.EmailOtpExpireInSeconds > 3600 {
			return fmt.Errorf("EMAIL_OTP_EXPIRE_IN_SECONDS must be between 60 and 3600")
		}
		emailRequired := []struct {
			key   string
			value string
		}{{"MAIL_SENDER_EMAIL", cfg.MailSenderEmail}, {"MAIL_SENDER_PASSWORD", cfg.MailSenderPassword}, {"MAIL_SENDER_HOST", cfg.MailSenderHost}}
		missingEmail := make([]string, 0)
		for _, item := range emailRequired {
			if strings.TrimSpace(item.value) == "" {
				missingEmail = append(missingEmail, item.key)
			}
		}
		if cfg.MailSenderPort < 1 || cfg.MailSenderPort > 65535 {
			missingEmail = append(missingEmail, "MAIL_SENDER_PORT")
		}
		if len(missingEmail) > 0 {
			return fmt.Errorf("email authentication is enabled but SMTP configuration is invalid or missing: %s", strings.Join(missingEmail, ", "))
		}
	}
	if cfg.OTPMaxAttempts < 3 || cfg.OTPMaxAttempts > 10 {
		return fmt.Errorf("OTP_MAX_ATTEMPTS must be between 3 and 10")
	}
	if cfg.OTPResendCooldownSecs < 15 || cfg.OTPResendCooldownSecs > 900 {
		return fmt.Errorf("OTP_RESEND_COOLDOWN_SECONDS must be between 15 and 900")
	}
	if cfg.MaxUsersInGroup < 1 || cfg.MaxUsersInGroup > 500 {
		return fmt.Errorf("MAX_USERS_IN_GROUP must be between 1 and 500")
	}
	if cfg.MaxJSONBodyBytes < 1024 || cfg.MaxJSONBodyBytes > 10*1024*1024 {
		return fmt.Errorf("MAX_JSON_BODY_BYTES must be between 1024 and 10485760")
	}
	if cfg.HSTSMaxAgeSeconds < 0 || cfg.HSTSMaxAgeSeconds > 63072000 {
		return fmt.Errorf("HSTS_MAX_AGE_SECONDS must be between 0 and 63072000")
	}
	if cfg.GlobalRateLimitMax < 10 || cfg.GlobalRateLimitMax > 10000 || cfg.GlobalRateLimitWindow < 1 || cfg.GlobalRateLimitWindow > 3600 {
		return fmt.Errorf("global rate limit configuration is invalid")
	}
	if cfg.CORSMaxAge < 0 || cfg.CORSMaxAge > 86400 {
		return fmt.Errorf("CORS_MAX_AGE must be between 0 and 86400 seconds")
	}
	origins := cfg.EffectiveCORSAllowOrigins()
	if origins == "" {
		return fmt.Errorf("CORS_ALLOW_ORIGINS cannot be empty")
	}
	for _, origin := range strings.Split(origins, ",") {
		origin = strings.TrimSpace(origin)
		if origin == "*" && (cfg.CORSAllowCredentials || isProduction(cfg.AppEnv)) {
			return fmt.Errorf("CORS_ALLOW_ORIGINS cannot contain * with credentials or in production")
		}
		if origin != "*" {
			u, err := url.Parse(origin)
			scheme := strings.ToLower(u.Scheme)
			if err != nil || (scheme != "http" && scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("invalid CORS origin %q", origin)
			}
		}
	}
	methods := cfg.EffectiveCORSAllowMethods()
	headers := cfg.EffectiveCORSAllowHeaders()
	if methods == "" || headers == "" {
		return fmt.Errorf("CORS methods and headers cannot be empty")
	}
	allowedMethods := map[string]struct{}{"GET": {}, "HEAD": {}, "POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {}, "OPTIONS": {}}
	for _, method := range strings.Split(methods, ",") {
		method = strings.ToUpper(strings.TrimSpace(method))
		if _, ok := allowedMethods[method]; !ok {
			return fmt.Errorf("unsupported CORS method %q", method)
		}
	}
	if isProduction(cfg.AppEnv) && strings.Contains(headers, "*") {
		return fmt.Errorf("CORS_ALLOW_HEADERS cannot contain * in production")
	}
	if cfg.TrustProxyHeaders {
		if len(cfg.TrustedProxies()) == 0 {
			return fmt.Errorf("TRUSTED_PROXY_CIDRS is required when TRUST_PROXY_HEADERS=true")
		}
		for _, trusted := range cfg.TrustedProxies() {
			if net.ParseIP(trusted) == nil {
				if _, _, err := net.ParseCIDR(trusted); err != nil {
					return fmt.Errorf("invalid trusted proxy IP or CIDR %q", trusted)
				}
			}
		}
	}
	proxyHeaders := map[string]struct{}{"X-Forwarded-For": {}, "X-Real-IP": {}, "CF-Connecting-IP": {}, "True-Client-IP": {}}
	if _, ok := proxyHeaders[cfg.ProxyHeader]; !ok {
		return fmt.Errorf("unsupported PROXY_HEADER %q", cfg.ProxyHeader)
	}
	return nil
}
