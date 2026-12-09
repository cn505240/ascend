// Package config loads process configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config is the process configuration.
type Config struct {
	DatabaseURL string
	HTTPAddr    string
	JWTSecret   string
	// DevEndpoints enables POST /dev/token, which mints tokens for any seeded user.
	DevEndpoints bool

	AnthropicAPIKey   string
	AgentModel        string
	AgentEffort       string
	AgentTurnsPerHour int
	// AgentRefusalFallback opts into the API's server-side fallback model on safety declines.
	AgentRefusalFallback bool
}

const devSecret = "dev-only-secret-change-me"

// Load reads the configuration from the environment.
func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		HTTPAddr:          getenv("HTTP_ADDR", ":8080"),
		JWTSecret:         os.Getenv("JWT_SECRET"),
		DevEndpoints:      os.Getenv("DEV_ENDPOINTS") == "true",
		AnthropicAPIKey:   os.Getenv("ANTHROPIC_API_KEY"),
		AgentModel:        getenv("AGENT_MODEL", "claude-opus-5-5"),
		AgentEffort:       getenv("AGENT_EFFORT", "low"),
		AgentTurnsPerHour: 30,
		// On by default; set AGENT_REFUSAL_FALLBACK=false if the API key can't use the beta.
		AgentRefusalFallback: os.Getenv("AGENT_REFUSAL_FALLBACK") != "false",
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.JWTSecret == "" {
		if !cfg.DevEndpoints {
			return Config{}, fmt.Errorf("JWT_SECRET is required unless DEV_ENDPOINTS=true")
		}
		cfg.JWTSecret = devSecret
	}
	if v := os.Getenv("AGENT_TURNS_PER_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("AGENT_TURNS_PER_HOUR must be a positive integer")
		}
		cfg.AgentTurnsPerHour = n
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
