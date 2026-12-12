package main

import (
	"context"
	"errors"
	"frontend/database/sqlite"
	"frontend/internal/router"
	"frontend/internal/telemetry"
	"frontend/storage"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
)

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		slog.Warn("invalid configuration value", "key", key, "value", value)
		return fallback
	}
	return parsed
}

func envDuration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		slog.Warn("invalid configuration value", "key", key, "value", value)
		return fallback
	}
	return parsed
}

func staticFileServer() http.Handler {
	files := http.FileServer(http.Dir("static"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/vendor/") {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		if r.URL.Path == "/css/output.css" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func main() {
	// .env is optional: production deployments pass variables through systemd.
	_ = godotenv.Load(".env")

	telemetry.Init("otero-platform")

	b2, err := storage.Init()
	if err != nil {
		slog.Error("storage.init_failed", "error", err)
		os.Exit(1)
	}
	slog.Info("storage.ready")

	dbPath := envOr("DB_PATH", "data/school.sqlite")
	seedDemo := os.Getenv("SEED_DEMO") == "true"

	store, err := sqlite.Init(dbPath, seedDemo)
	if err != nil {
		slog.Error("database.init_failed", "error", err, "path", dbPath)
		os.Exit(1)
	}
	defer store.Close()

	app := router.New(store, b2, router.Options{
		CookieSecure:     os.Getenv("COOKIE_SECURE") == "true",
		TrustProxy:       os.Getenv("TRUST_PROXY") == "true",
		LoginMaxAttempts: envInt("LOGIN_MAX_ATTEMPTS", 10),
		LoginWindow:      envDuration("LOGIN_WINDOW", 5*time.Minute),
		LoginBlock:       envDuration("LOGIN_BLOCK", 15*time.Minute),
	})

	mux := http.NewServeMux()
	mux.Handle("/", app)
	mux.Handle("/static/", http.StripPrefix("/static/", staticFileServer()))

	addr := envOr("LISTEN_ADDR", ":3000")
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Minute,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		telemetry.Event(context.Background(), "server.started", "addr", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server.error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("server.shutdown_failed", "error", err)
	}
}
