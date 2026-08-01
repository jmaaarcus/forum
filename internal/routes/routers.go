package routes

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/message"
	"github.com/jmaaarcus/forum/internal/middleware"
)

type Endpoint struct {
	DB *database.DB
}

func browserWebSocketAuth(c *fiber.Ctx, db *database.DB, allowedOrigins map[string]struct{}, allowAnyOrigin bool) error {
	if !websocket.IsWebSocketUpgrade(c) {
		return fiber.ErrUpgradeRequired
	}
	if origin := strings.TrimSpace(c.Get(fiber.HeaderOrigin)); origin != "" && !allowAnyOrigin {
		if _, ok := allowedOrigins[origin]; !ok {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"status": "failure", "type": "origin_not_allowed", "message": "WebSocket origin is not allowed",
			})
		}
	}

	token := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
	if token == "" {
		// Browser WebSocket APIs cannot set Authorization. Accept the token as
		// the second WebSocket subprotocol: ["bearer", "<access-token>"].
		protocols := strings.Split(c.Get("Sec-WebSocket-Protocol"), ",")
		for i := range protocols {
			protocols[i] = strings.TrimSpace(protocols[i])
		}
		if len(protocols) >= 2 && strings.EqualFold(protocols[0], "bearer") && protocols[1] != "" {
			token = "Bearer " + protocols[1]
			c.Set("Sec-WebSocket-Protocol", "bearer")
		}
	}
	if token == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"status": "failure", "type": "invalid_token", "message": "WebSocket authentication required",
		})
	}
	user, authErr := middleware.GetUser(token, db)
	if authErr != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"status": "failure", "type": "invalid_token", "message": "WebSocket authentication failed",
		})
	}
	c.Locals("websocketAuthorization", token)
	c.Locals("websocketUser", user)
	return c.Next()
}

func noStore(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Pragma", "no-cache")
	return c.Next()
}

func endpointLimiter(max int, expiration time.Duration) fiber.Handler {
	return limiter.New(limiter.Config{
		Max:        max,
		Expiration: expiration,
		KeyGenerator: func(c *fiber.Ctx) string {
			return c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			c.Set("Retry-After", strconv.Itoa(int(expiration.Seconds())))
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"status": "failure", "type": "rate_limited", "message": "Too many requests",
			})
		},
		LimiterMiddleware: limiter.SlidingWindow{},
	})
}

func SetupRoutes(app *fiber.App, db *database.DB) {
	endpoint := Endpoint{DB: db}
	authLimiter := endpointLimiter(10, 5*time.Minute)
	otpLimiter := endpointLimiter(5, 15*time.Minute)
	refreshLimiter := endpointLimiter(30, 5*time.Minute)
	sensitiveLimiter := endpointLimiter(5, 15*time.Minute)
	uploadLimiter := endpointLimiter(20, 10*time.Minute)
	contentLimiter := endpointLimiter(60, 10*time.Minute)
	voteLimiter := endpointLimiter(120, 5*time.Minute)
	messageLimiter := endpointLimiter(120, 5*time.Minute)
	cfg := config.GetConfig()
	allowedWebSocketOrigins := make(map[string]struct{})
	allowAnyWebSocketOrigin := false
	for _, origin := range strings.Split(cfg.EffectiveCORSAllowOrigins(), ",") {
		origin = strings.TrimSpace(origin)
		if origin == "*" {
			allowAnyWebSocketOrigin = true
		} else if origin != "" {
			allowedWebSocketOrigins[origin] = struct{}{}
		}
	}
	app.Get("/health", endpoint.Health)
	api := app.Group("/api/v1")

	// auth
	authRouter := api.Group("/auth", noStore)
	authRouter.Get("/capabilities", middleware.AuthCapabilities)
	authRouter.Post("/sign_up", authLimiter, func(c *fiber.Ctx) error {
		return middleware.SignUp(c, db)
	})
	authRouter.Post("/sign_in", authLimiter, func(c *fiber.Ctx) error {
		return middleware.SignIn(c, db)
	})
	authRouter.Post("/sign_out", func(c *fiber.Ctx) error {
		return middleware.AuthMiddleware(c, db)
	}, func(c *fiber.Ctx) error {
		return middleware.SignOut(c, db)
	})
	// email must be verified to sign in
	authRouter.Post("/verify_email", otpLimiter, func(c *fiber.Ctx) error {
		return middleware.VerifyEmail(c, db)
	})
	authRouter.Post("/resend_verification_email", otpLimiter, func(c *fiber.Ctx) error {
		return middleware.ResendVerificationEmail(c, db)
	})
	authRouter.Post("/send_password_reset_otp", otpLimiter, func(c *fiber.Ctx) error {
		return middleware.SendPasswordResetOtp(c, db)
	})
	authRouter.Post("/set_new_password", otpLimiter, func(c *fiber.Ctx) error {
		return middleware.SetNewPassword(c, db)
	})
	authRouter.Post("/refresh_token", refreshLimiter, func(c *fiber.Ctx) error {
		return middleware.RefreshToken(c, db)
	})

	// MongoDB GridFS-backed attachments. File IDs are unguessable ObjectIDs;
	// forum images must remain directly loadable by browsers without custom headers.
	api.Get("/files/:id", endpoint.DownloadForumFile)

	// Mathematics forum
	forumRouter := api.Group("/forum")
	forumRouter.Get("/questions", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveQuestions)
	forumRouter.Get("/questions/:slug", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveQuestion)
	forumRouter.Get("/questions/:slug/related", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveRelatedQuestions)
	forumRouter.Get("/questions/:slug/answers", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveAnswers)
	forumRouter.Get("/questions/:slug/comments", endpoint.RetrieveQuestionComments)
	forumRouter.Get("/answers/:answer_id/comments", endpoint.RetrieveAnswerComments)
	forumRouter.Get("/tags", endpoint.RetrieveForumTags)

	securedForum := forumRouter.Group("", noStore, func(c *fiber.Ctx) error {
		return middleware.AuthMiddleware(c, db)
	})
	securedForum.Post("/questions", contentLimiter, uploadLimiter, endpoint.CreateQuestion)
	securedForum.Patch("/questions/:slug", uploadLimiter, endpoint.UpdateQuestion)
	securedForum.Delete("/questions/:slug", endpoint.DeleteQuestion)
	securedForum.Post("/questions/:slug/vote", voteLimiter, endpoint.VoteQuestion)
	securedForum.Post("/questions/:slug/answers", contentLimiter, uploadLimiter, endpoint.CreateAnswer)
	securedForum.Post("/questions/:slug/comments", contentLimiter, endpoint.CreateQuestionComment)
	securedForum.Post("/questions/:slug/answers/:answer_id/accept", endpoint.AcceptAnswer)
	securedForum.Patch("/answers/:answer_id", uploadLimiter, endpoint.UpdateAnswer)
	securedForum.Post("/answers/:answer_id/vote", voteLimiter, endpoint.VoteAnswer)
	securedForum.Post("/answers/:answer_id/comments", contentLimiter, endpoint.CreateAnswerComment)
	securedForum.Delete("/answers/:answer_id", endpoint.DeleteAnswer)
	securedForum.Post("/comments/:comment_id/replies", contentLimiter, endpoint.ReplyToForumComment)
	securedForum.Patch("/comments/:comment_id", endpoint.UpdateForumComment)
	securedForum.Delete("/comments/:comment_id", endpoint.DeleteForumComment)

	// user profile
	profileRouter := api.Group("/profiles")
	profileRouter.Get("/cities", endpoint.RetrieveCities)
	profileRouter.Get("", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveUsers)
	profileRouter.Get("/profile/:username", endpoint.RetrieveUserProfile)
	profileRouter.Get("/profile/:username/forum", func(c *fiber.Ctx) error {
		return middleware.GuestMiddleware(c, db)
	}, endpoint.RetrieveForumProfile)

	securedProfiles := profileRouter.Group("", noStore, func(c *fiber.Ctx) error {
		return middleware.AuthMiddleware(c, db)
	})
	securedProfiles.Get("/me", endpoint.RetrieveCurrentUser)
	securedProfiles.Patch("/profile", endpoint.UpdateProfile)
	securedProfiles.Patch("/profile/media", uploadLimiter, endpoint.UpdateProfileMedia)
	securedProfiles.Delete("/profile", sensitiveLimiter, endpoint.DeleteUser)
	// Profile search and account settings are retained for forum identity.

	// communication
	messageRouter := api.Group("/chats", noStore, func(c *fiber.Ctx) error {
		return middleware.AuthMiddleware(c, db)
	})
	messageRouter.Get("", endpoint.RetrieveUserChats)
	messageRouter.Post("", messageLimiter, endpoint.SendMessage)
	messageRouter.Post("/messages", messageLimiter, uploadLimiter, endpoint.SendMessageWithAttachments)
	messageRouter.Get("/:chat_id", endpoint.RetrieveMessages)
	messageRouter.Patch("/:chat_id", endpoint.UpdateGroupChat)
	messageRouter.Delete("/:chat_id", endpoint.DeleteGroupChat)
	messageRouter.Delete("/:chat_id/members/me", endpoint.LeaveGroupChat)
	messageRouter.Put("/messages/:message_id", endpoint.UpdateMessage)
	messageRouter.Delete("/messages/:message_id", endpoint.DeleteMessage)
	messageRouter.Post("/groups/group", contentLimiter, endpoint.CreateGroupChat)

	// websocket
	api.Get("/ws/chats/:id", func(c *fiber.Ctx) error {
		return browserWebSocketAuth(c, db, allowedWebSocketOrigins, allowAnyWebSocketOrigin)
	}, websocket.New(func(c *websocket.Conn) {
		message.ChatSocket(c, db)
	}))
}
