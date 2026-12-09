// Command api serves the approval workflow REST API and the agent chat endpoint.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cn505240/ascend/internal/agent"
	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/httpapi"
	"github.com/cn505240/ascend/internal/llm"
	"github.com/cn505240/ascend/internal/platform/auth"
	"github.com/cn505240/ascend/internal/platform/config"
	"github.com/cn505240/ascend/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("api failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	st := store.New(pool)
	svc := app.New(st)
	var assistant *agent.Agent
	if cfg.AnthropicAPIKey != "" {
		model := llm.NewClaude(llm.ClaudeConfig{APIKey: cfg.AnthropicAPIKey, Model: cfg.AgentModel,
			Effort: cfg.AgentEffort, RefusalFallback: cfg.AgentRefusalFallback})
		assistant = agent.New(svc, st, model, agent.Config{TurnsPerHour: cfg.AgentTurnsPerHour})
	} else {
		slog.Warn("ANTHROPIC_API_KEY is not set; /agent endpoints will return 503")
	}
	server := httpapi.New(httpapi.Config{
		Service: svc,
		Tokens:  auth.NewTokens(cfg.JWTSecret, 12*time.Hour),
		Ready:   func(ctx context.Context) error { return pool.Ping(ctx) },
		DevMode: cfg.DevEndpoints,
		Agent:   assistant,
	})

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: server.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	slog.Info("listening", "addr", cfg.HTTPAddr, "dev_endpoints", cfg.DevEndpoints)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
