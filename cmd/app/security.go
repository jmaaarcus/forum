package main

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/pkg/utils"
)

func securityHeaders(cfg config.Config) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
		c.Set(fiber.HeaderXFrameOptions, "DENY")
		c.Set(fiber.HeaderReferrerPolicy, "no-referrer")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		c.Set("Cross-Origin-Opener-Policy", "same-origin")
		c.Set("Cross-Origin-Resource-Policy", "same-site")
		c.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		c.Set("X-Permitted-Cross-Domain-Policies", "none")
		c.Set("X-Download-Options", "noopen")
		if strings.EqualFold(cfg.AppEnv, "production") && cfg.HSTSMaxAgeSeconds > 0 {
			proto := strings.ToLower(strings.TrimSpace(c.Protocol()))
			forwardedProto := strings.ToLower(strings.TrimSpace(c.Get("X-Forwarded-Proto")))
			if proto == "https" || (cfg.TrustProxyHeaders && forwardedProto == "https") {
				c.Set(fiber.HeaderStrictTransportSecurity, "max-age="+strconv.Itoa(cfg.HSTSMaxAgeSeconds)+"; includeSubDomains")
			}
		}
		return c.Next()
	}
}

// requestBodyGuard keeps the large server body allowance available only for
// multipart GridFS uploads. JSON/form requests are limited independently.
func requestBodyGuard(cfg config.Config) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead || c.Method() == fiber.MethodOptions {
			return c.Next()
		}
		contentType := strings.ToLower(strings.TrimSpace(c.Get(fiber.HeaderContentType)))
		if strings.HasPrefix(contentType, fiber.MIMEMultipartForm) {
			return c.Next()
		}
		if length := c.Context().Request.Header.ContentLength(); length > cfg.MaxJSONBodyBytes || len(c.Body()) > cfg.MaxJSONBodyBytes {
			return c.Status(fiber.StatusRequestEntityTooLarge).JSON(utils.RequestErr(
				utils.ERR_INVALID_REQUEST,
				"Request body is too large",
			))
		}
		return c.Next()
	}
}
