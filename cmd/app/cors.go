package main

import (
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/jmaaarcus/forum/internal/config"
)

func buildCORSConfig(cfg config.Config) cors.Config {
	return cors.Config{
		AllowOrigins:     cfg.EffectiveCORSAllowOrigins(),
		AllowMethods:     cfg.EffectiveCORSAllowMethods(),
		AllowHeaders:     cfg.EffectiveCORSAllowHeaders(),
		AllowCredentials: cfg.CORSAllowCredentials,
		ExposeHeaders:    cfg.EffectiveCORSExposeHeaders(),
		MaxAge:           cfg.CORSMaxAge,
	}
}
