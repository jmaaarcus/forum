package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/jmaaarcus/forum/pkg/utils"
)

func GetUser(token string, db *database.DB) (*models.User, *string) {
	parts := strings.Fields(strings.TrimSpace(token))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		e := "Bearer token is not provided"
		return nil, &e
	}
	return DecodeAccessToken(parts[1], db)
}
func RequestUser(c *fiber.Ctx) *models.User { user, _ := c.Locals("user").(*models.User); return user }
func AuthMiddleware(c *fiber.Ctx, db *database.DB) error {
	token := c.Get("Authorization")
	if token == "" {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_UNAUTHORIZED_USER, "Unauthorized User!"))
	}
	user, e := GetUser(token, db)
	if e != nil {
		return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_TOKEN, *e))
	}
	c.Locals("user", user)
	return c.Next()
}
func GuestMiddleware(c *fiber.Ctx, db *database.DB) error {
	token := c.Get("Authorization")
	var user *models.User
	if token != "" {
		u, e := GetUser(token, db)
		if e != nil {
			return c.Status(401).JSON(utils.RequestErr(utils.ERR_INVALID_TOKEN, *e))
		}
		user = u
	}
	c.Locals("user", user)
	return c.Next()
}
