package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	_, err := Load()
	assert.ErrorContains(t, err, "DATABASE_URL")

	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("DEV_ENDPOINTS", "")
	t.Setenv("JWT_SECRET", "")
	_, err = Load()
	assert.ErrorContains(t, err, "JWT_SECRET is required", "production mode needs a real secret")

	t.Setenv("DEV_ENDPOINTS", "true")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, devSecret, cfg.JWTSecret)
	assert.Equal(t, ":8080", cfg.HTTPAddr)
	assert.Equal(t, "claude-opus-5-5", cfg.AgentModel)
	assert.Equal(t, 30, cfg.AgentTurnsPerHour)
	assert.True(t, cfg.AgentRefusalFallback)

	t.Setenv("JWT_SECRET", "real")
	t.Setenv("AGENT_TURNS_PER_HOUR", "5")
	t.Setenv("AGENT_REFUSAL_FALLBACK", "false")
	t.Setenv("HTTP_ADDR", ":9000")
	cfg, err = Load()
	require.NoError(t, err)
	assert.Equal(t, "real", cfg.JWTSecret)
	assert.Equal(t, 5, cfg.AgentTurnsPerHour)
	assert.False(t, cfg.AgentRefusalFallback)
	assert.Equal(t, ":9000", cfg.HTTPAddr)

	t.Setenv("AGENT_TURNS_PER_HOUR", "lots")
	_, err = Load()
	assert.ErrorContains(t, err, "AGENT_TURNS_PER_HOUR")
}
