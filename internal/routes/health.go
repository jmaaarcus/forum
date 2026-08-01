package routes

import (
	"context"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
)

var healthCache struct {
	sync.Mutex
	checkedAt time.Time
	available bool
}

func (endpoint Endpoint) Health(c *fiber.Ctx) error {
	healthCache.Lock()
	if time.Since(healthCache.checkedAt) >= 5*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		healthCache.available = endpoint.DB.Ping(ctx) == nil
		healthCache.checkedAt = time.Now().UTC()
		cancel()
	}
	available := healthCache.available
	healthCache.Unlock()

	c.Set(fiber.HeaderCacheControl, "no-store")
	if !available {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "failure"})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "success"})
}
