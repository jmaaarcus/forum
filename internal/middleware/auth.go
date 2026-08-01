package middleware

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/email"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/internal/schemas"
	"github.com/jmaaarcus/forum/pkg/utils"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var (
	errOTPCooldown    = errors.New("otp resend cooldown")
	dummyPasswordHash = func() string {
		hash, err := utils.HashPassword("forum-dummy-password-never-used")
		if err != nil {
			panic("unable to initialize password timing guard")
		}
		return hash
	}()
)

func saveUser(ctx context.Context, db *database.DB, user *models.User) error {
	user.UpdatedAt = time.Now().UTC()
	return db.ReplaceByID(ctx, database.Users, user.ID, user)
}

func findUser(ctx context.Context, db *database.DB, filter any) (models.User, error) {
	var user models.User
	err := db.FindOne(ctx, database.Users, filter, &user)
	return user, err
}

func otpDigest(code uint32) string {
	mac := hmac.New(sha256.New, RefreshTokenSecretKey)
	_, _ = fmt.Fprintf(mac, "%06d", code)
	return fmt.Sprintf("%x", mac.Sum(nil))
}

func regenerateOTP(ctx context.Context, db *database.DB, userID uuid.UUID, force bool) (models.Otp, uint32, error) {
	var otp models.Otp
	err := db.FindOne(ctx, database.OTPs, bson.M{"user_id": userID}, &otp)
	if err != nil && !database.IsNotFound(err) {
		return otp, 0, err
	}
	if otp.ID == nil {
		otp = models.Otp{BaseModel: models.NewBaseModel(), UserId: userID}
	} else if !force && time.Since(otp.UpdatedAt) < time.Duration(cfg.OTPResendCooldownSecs)*time.Second {
		return otp, 0, errOTPCooldown
	}
	code := utils.GetRandomInt(6)
	now := time.Now().UTC()
	otp.BaseModel.Ensure()
	otp.UpdatedAt = now
	otp.CodeHash = otpDigest(code)
	otp.Attempts = 0
	otp.ExpiresAt = now.Add(time.Duration(cfg.EmailOtpExpireInSeconds) * time.Second)
	_, err = db.Collection(database.OTPs).ReplaceOne(ctx, bson.M{"user_id": userID}, &otp, options.Replace().SetUpsert(true))
	return otp, code, err
}

func verifyOTP(ctx context.Context, db *database.DB, userID uuid.UUID, code uint32) (models.Otp, bool, error) {
	now := time.Now().UTC()
	validFilter := bson.M{
		"user_id":    userID,
		"code_hash":  otpDigest(code),
		"expires_at": bson.M{"$gt": now},
		"attempts":   bson.M{"$lt": cfg.OTPMaxAttempts},
	}
	var otp models.Otp
	if err := db.Collection(database.OTPs).FindOneAndDelete(ctx, validFilter).Decode(&otp); err == nil {
		// FindOneAndDelete makes each OTP single-use, including under concurrent
		// verification or password-reset requests.
		return otp, true, nil
	} else if !database.IsNotFound(err) {
		return otp, false, err
	}

	// Count every invalid attempt atomically. A read-modify-write counter allows
	// concurrent requests to overwrite each other and bypass the attempt limit.
	invalidFilter := bson.M{
		"user_id":    userID,
		"expires_at": bson.M{"$gt": now},
		"attempts":   bson.M{"$lt": cfg.OTPMaxAttempts},
	}
	err := db.Collection(database.OTPs).FindOneAndUpdate(
		ctx,
		invalidFilter,
		bson.M{"$inc": bson.M{"attempts": 1}, "$set": bson.M{"updated_at": now}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&otp)
	if database.IsNotFound(err) {
		return otp, false, nil
	}
	if err != nil {
		return otp, false, err
	}
	if otp.Attempts >= cfg.OTPMaxAttempts {
		if _, err := db.Collection(database.OTPs).DeleteOne(ctx, bson.M{"_id": otp.ID, "attempts": bson.M{"$gte": cfg.OTPMaxAttempts}}); err != nil {
			return otp, false, err
		}
	}
	return otp, false, nil
}

func restoreConsumedOTP(ctx context.Context, db *database.DB, otp models.Otp) {
	if otp.ID == nil {
		return
	}
	_, err := db.Collection(database.OTPs).UpdateOne(
		ctx,
		bson.M{"user_id": otp.UserId},
		bson.M{"$setOnInsert": bson.M{
			"_id": otp.ID, "user_id": otp.UserId, "code_hash": otp.CodeHash,
			"attempts": otp.Attempts, "expires_at": otp.ExpiresAt,
			"created_at": otp.CreatedAt, "updated_at": otp.UpdatedAt,
		}},
		options.UpdateOne().SetUpsert(true),
	)
	if err != nil {
		log.Printf("restore consumed OTP for user %s: %v", otp.UserId.String(), err)
	}
}

func setSessionTokens(user *models.User, access, refresh string) {
	accessDigest := TokenDigest(access)
	refreshDigest := TokenDigest(refresh)
	user.Access = &accessDigest
	user.Refresh = &refreshDigest
}

func AuthCapabilities(c *fiber.Ctx) error {
	return c.Status(fiber.StatusOK).JSON(schemas.AuthCapabilitiesResponseSchema{
		ResponseSchema: OKResponse("Authentication capabilities fetched"),
		Data: schemas.AuthCapabilitiesDataSchema{
			EmailAuthEnabled:     cfg.EmailAuthEnabled,
			VerificationRequired: cfg.EmailAuthEnabled,
			PasswordResetEnabled: cfg.EmailAuthEnabled,
		},
	})
}

func emailAuthDisabled(c *fiber.Ctx) error {
	return c.Status(fiber.StatusConflict).JSON(utils.RequestErr(utils.ERR_FEATURE_DISABLED, "Email verification and OTP authentication are disabled"))
}

func SignUp(c *fiber.Ctx, db *database.DB) error {
	data := schemas.SignUpUser{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	data.Email = strings.ToLower(strings.TrimSpace(data.Email))
	data.Username = strings.ToLower(strings.TrimSpace(data.Username))
	data.FirstName = strings.TrimSpace(data.FirstName)
	data.LastName = strings.TrimSpace(data.LastName)

	passwordHash, hashErr := utils.HashPassword(data.Password)
	if hashErr != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Password cannot be processed"))
	}
	user := models.User{
		BaseModel:       models.NewBaseModel(),
		FirstName:       data.FirstName,
		LastName:        data.LastName,
		Username:        data.Username,
		Email:           data.Email,
		Password:        passwordHash,
		TermsAgreement:  data.TermsAgreement,
		IsEmailVerified: !cfg.EmailAuthEnabled,
	}
	responseData := schemas.SignUpResponseDataSchema{Email: user.Email, VerificationRequired: cfg.EmailAuthEnabled}
	if !cfg.EmailAuthEnabled {
		access, err := GenerateAccessToken(user.ID, user.Username)
		if err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate access token"))
		}
		refresh, err := GenerateRefreshToken()
		if err != nil {
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate refresh token"))
		}
		setSessionTokens(&user, access, refresh)
		responseData.Access = access
		responseData.Refresh = refresh
	}

	ctx, cancel := db.Context()
	defer cancel()
	if err := db.Insert(ctx, database.Users, &user); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return c.Status(422).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Email or username is already registered"))
		}
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create account"))
	}

	if cfg.EmailAuthEnabled {
		_, code, err := regenerateOTP(ctx, db, user.ID, true)
		if err != nil {
			if rollbackErr := db.DeleteByID(ctx, database.Users, user.ID); rollbackErr != nil {
				log.Printf("rollback user %s after OTP creation failure: %v", user.ID.String(), rollbackErr)
			}
			return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create verification OTP"))
		}
		go email.SendEmail(&user, "activate", &code)
	}

	message := "Registration successful"
	if cfg.EmailAuthEnabled {
		message = "Registration successful. Check your email for the verification code"
	}
	return c.Status(201).JSON(schemas.SignUpResponseSchema{ResponseSchema: OKResponse(message), Data: responseData})
}

func VerifyEmail(c *fiber.Ctx, db *database.DB) error {
	if !cfg.EmailAuthEnabled {
		return emailAuthDisabled(c)
	}
	data := schemas.VerifyEmailRequestSchema{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	data.Email = strings.ToLower(strings.TrimSpace(data.Email))
	ctx, cancel := db.Context()
	defer cancel()
	user, err := findUser(ctx, db, bson.M{"email": data.Email})
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INCORRECT_OTP, "Invalid or expired verification code"))
	}
	if user.IsEmailVerified {
		return c.Status(200).JSON(OKResponse("Email already verified"))
	}
	otp, valid, verifyErr := verifyOTP(ctx, db, user.ID, data.Otp)
	if verifyErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to verify code"))
	}
	if !valid {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INCORRECT_OTP, "Invalid or expired verification code"))
	}
	user.IsEmailVerified = true
	if saveUser(ctx, db, &user) != nil {
		restoreConsumedOTP(ctx, db, otp)
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to verify account"))
	}
	go email.SendEmail(&user, "welcome", nil)
	return c.Status(200).JSON(OKResponse("Account verification successful"))
}

func ResendVerificationEmail(c *fiber.Ctx, db *database.DB) error { return sendOTP(c, db, "activate") }
func SendPasswordResetOtp(c *fiber.Ctx, db *database.DB) error    { return sendOTP(c, db, "reset") }

func sendOTP(c *fiber.Ctx, db *database.DB, kind string) error {
	if !cfg.EmailAuthEnabled {
		return emailAuthDisabled(c)
	}
	data := schemas.EmailRequestSchema{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	data.Email = strings.ToLower(strings.TrimSpace(data.Email))
	ctx, cancel := db.Context()
	defer cancel()
	user, err := findUser(ctx, db, bson.M{"email": data.Email})
	genericMessage := "If the account is eligible, an email has been sent"
	if err != nil || (kind == "activate" && user.IsEmailVerified) {
		return c.Status(200).JSON(OKResponse(genericMessage))
	}
	_, code, err := regenerateOTP(ctx, db, user.ID, false)
	if errors.Is(err, errOTPCooldown) {
		return c.Status(429).JSON(utils.RequestErr("rate_limited", "Please wait before requesting another code"))
	}
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to create OTP"))
	}
	go email.SendEmail(&user, kind, &code)
	return c.Status(200).JSON(OKResponse(genericMessage))
}

func SetNewPassword(c *fiber.Ctx, db *database.DB) error {
	if !cfg.EmailAuthEnabled {
		return emailAuthDisabled(c)
	}
	data := schemas.SetNewPasswordSchema{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	data.Email = strings.ToLower(strings.TrimSpace(data.Email))
	ctx, cancel := db.Context()
	defer cancel()
	user, err := findUser(ctx, db, bson.M{"email": data.Email})
	if err != nil {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INCORRECT_OTP, "Invalid or expired verification code"))
	}
	passwordHash, hashErr := utils.HashPassword(data.Password)
	if hashErr != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(utils.RequestErr(utils.ERR_INVALID_ENTRY, "Password cannot be processed"))
	}
	otp, valid, verifyErr := verifyOTP(ctx, db, user.ID, data.Otp)
	if verifyErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to verify code"))
	}
	if !valid {
		return c.Status(400).JSON(utils.RequestErr(utils.ERR_INCORRECT_OTP, "Invalid or expired verification code"))
	}
	user.Password = passwordHash
	user.Access = nil
	user.Refresh = nil
	if saveUser(ctx, db, &user) != nil {
		restoreConsumedOTP(ctx, db, otp)
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to reset password"))
	}
	go email.SendEmail(&user, "reset-success", nil)
	return c.Status(200).JSON(OKResponse("Password reset successful"))
}

func SignIn(c *fiber.Ctx, db *database.DB) error {
	data := schemas.SignInSchema{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	data.Email = strings.ToLower(strings.TrimSpace(data.Email))
	ctx, cancel := db.Context()
	defer cancel()
	user, err := findUser(ctx, db, bson.M{"email": data.Email})
	if err != nil {
		_ = utils.CheckPasswordHash(data.Password, dummyPasswordHash)
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_CREDENTIALS, "Invalid credentials"))
	}
	if !utils.CheckPasswordHash(data.Password, user.Password) {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_CREDENTIALS, "Invalid credentials"))
	}
	if cfg.EmailAuthEnabled && !user.IsEmailVerified {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_UNVERIFIED_USER, "Verify your email first"))
	}
	access, err := GenerateAccessToken(user.ID, user.Username)
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate access token"))
	}
	refresh, err := GenerateRefreshToken()
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate refresh token"))
	}
	setSessionTokens(&user, access, refresh)
	if saveUser(ctx, db, &user) != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to save session"))
	}
	return c.Status(200).JSON(schemas.SignInResponseSchema{ResponseSchema: OKResponse("Login successful"), Data: schemas.TokensResponseSchema{Access: access, Refresh: refresh}})
}

func RefreshToken(c *fiber.Ctx, db *database.DB) error {
	data := schemas.RefreshTokenSchema{}
	if code, validationErr := utils.ValidateRequest(c, &data); validationErr != nil {
		return c.Status(*code).JSON(validationErr)
	}
	if !DecodeRefreshToken(data.Refresh) {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_TOKEN, "Refresh token is invalid or expired"))
	}
	ctx, cancel := db.Context()
	defer cancel()
	oldDigest := TokenDigest(data.Refresh)
	user, err := findUser(ctx, db, bson.M{"refresh": oldDigest})
	if err != nil {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_TOKEN, "Refresh token is invalid or expired"))
	}
	access, err := GenerateAccessToken(user.ID, user.Username)
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate access token"))
	}
	refresh, err := GenerateRefreshToken()
	if err != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to generate refresh token"))
	}
	result, updateErr := db.Collection(database.Users).UpdateOne(
		ctx,
		bson.M{"_id": user.ID, "refresh": oldDigest},
		bson.M{"$set": bson.M{"access": TokenDigest(access), "refresh": TokenDigest(refresh), "updated_at": time.Now().UTC()}},
	)
	if updateErr != nil {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to rotate session"))
	}
	if result.MatchedCount != 1 {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_TOKEN, "Refresh token was already used"))
	}
	return c.Status(200).JSON(schemas.SignInResponseSchema{ResponseSchema: OKResponse("Tokens refreshed"), Data: schemas.TokensResponseSchema{Access: access, Refresh: refresh}})
}

func SignOut(c *fiber.Ctx, db *database.DB) error {
	user := RequestUser(c)
	if user == nil {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Unauthorized user"))
	}
	ctx, cancel := db.Context()
	defer cancel()
	result, err := db.Collection(database.Users).UpdateOne(
		ctx,
		bson.M{"_id": user.ID},
		bson.M{"$unset": bson.M{"access": "", "refresh": ""}, "$set": bson.M{"updated_at": time.Now().UTC()}},
	)
	if err != nil || result.MatchedCount != 1 {
		return c.Status(500).JSON(utils.RequestErr(utils.ERR_SERVER_ERROR, "Unable to end session"))
	}
	return c.Status(200).JSON(OKResponse("Logout successful"))
}
