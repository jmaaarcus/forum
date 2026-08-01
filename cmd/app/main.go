package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	fiberlogger "github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"
	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/routes"
	"github.com/jmaaarcus/forum/pkg/utils"
)

const maxMultipartBodyBytes = 220 * 1024 * 1024

func main() {
	cfg := config.GetConfig()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}
	db := database.ConnectDatabase()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Close(ctx); err != nil {
			log.Printf("close MongoDB connection: %v", err)
		}
	}()

	app := fiber.New(fiber.Config{
		AppName:                 "Forum API",
		ServerHeader:            "",
		DisableStartupMessage:   true,
		BodyLimit:               maxMultipartBodyBytes,
		ReadTimeout:             5 * time.Minute,
		WriteTimeout:            5 * time.Minute,
		IdleTimeout:             60 * time.Second,
		ReadBufferSize:          16 * 1024,
		EnableIPValidation:      true,
		EnableTrustedProxyCheck: cfg.TrustProxyHeaders,
		TrustedProxies:          cfg.TrustedProxies(),
		ProxyHeader:             cfg.ProxyHeader,
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			message := "Internal server error"
			responseCode := utils.ERR_SERVER_ERROR
			if fiberErr, ok := err.(*fiber.Error); ok {
				code = fiberErr.Code
				if code < 500 {
					message = fiberErr.Message
					responseCode = "http_error"
				}
			} else {
				log.Printf("request_id=%s unhandled request error: %v", c.GetRespHeader(fiber.HeaderXRequestID), err)
			}
			return c.Status(code).JSON(utils.RequestErr(responseCode, message))
		},
	})

	app.Use(requestid.New(requestid.Config{Header: fiber.HeaderXRequestID}))
	app.Use(recover.New(recover.Config{EnableStackTrace: false}))
	app.Use(securityHeaders(cfg))
	app.Use(requestBodyGuard(cfg))
	app.Use(compress.New(compress.Config{
		Level: compress.LevelBestSpeed,
		Next: func(c *fiber.Ctx) bool {
			path := c.Path()
			return strings.HasPrefix(path, "/api/v1/files/") || strings.HasPrefix(path, "/api/v1/ws")
		},
	}))
	if !strings.EqualFold(cfg.AppEnv, "production") {
		app.Use(fiberlogger.New(fiberlogger.Config{
			Format:     "${time} ${status} ${latency} ${ip} ${method} ${path} request_id=${locals:requestid}\n",
			TimeFormat: time.RFC3339,
		}))
	}
	app.Use(cors.New(buildCORSConfig(cfg)))
	app.Use(limiter.New(limiter.Config{
		Max:        cfg.GlobalRateLimitMax,
		Expiration: time.Duration(cfg.GlobalRateLimitWindow) * time.Second,
		KeyGenerator: func(c *fiber.Ctx) string {
			return c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			c.Set("Retry-After", fmt.Sprintf("%d", cfg.GlobalRateLimitWindow))
			return c.Status(fiber.StatusTooManyRequests).JSON(utils.RequestErr("rate_limited", "Too many requests"))
		},
		LimiterMiddleware: limiter.SlidingWindow{},
	}))

	app.Use("/api/v1/ws", func(c *fiber.Ctx) error {
		if websocket.IsWebSocketUpgrade(c) {
			return c.Next()
		}
		return fiber.ErrUpgradeRequired
	})

	routes.SetupRoutes(app, db)
	app.Use(func(c *fiber.Ctx) error { return fiber.ErrNotFound })

	address := fmt.Sprintf("%s:%d", cfg.AppHost, cfg.AppPort)
	serverErr := make(chan error, 1)
	go func() { serverErr <- app.Listen(address) }()
	log.Printf("API listening on %s", address)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-stop:
		log.Printf("received signal %s", sig)
	case err := <-serverErr:
		log.Fatalf("server failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		if err := app.Shutdown(); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}()
	select {
	case <-shutdownDone:
	case <-ctx.Done():
		log.Println("shutdown timed out")
	}
}
