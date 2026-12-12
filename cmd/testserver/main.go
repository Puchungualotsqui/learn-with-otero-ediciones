// Command testserver runs a deterministic copy of the application for browser
// tests. It uses a temporary SQLite database, the demo seed users, and no B2 or
// SMTP access.
package main

import (
	"frontend/database/sqlite"
	"frontend/internal/router"
	"frontend/internal/telemetry"
	"frontend/storage"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func staticFileServer() http.Handler {
	files := http.FileServer(http.Dir("static"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}

func main() {
	// Deterministic test credentials. The browser suite logs in with these.
	os.Setenv("ADMIN_PASSWORD", "admin-test-password")
	os.Setenv("ENC_KEY", strings.Repeat("k", 32))
	os.Setenv("LOG_LEVEL", "info")
	os.Setenv("COOKIE_SECURE", "false")
	os.Setenv("TRUST_PROXY", "false")
	// Never send real mail from tests.
	os.Setenv("SMTP_HOST", "")
	os.Setenv("SMTP_PORT", "")
	os.Setenv("EMAIL_FROM", "")
	os.Setenv("EMAIL_PASSWORD", "")

	telemetry.Init("otero-platform-test")

	dataDir, err := os.MkdirTemp("", "otero-platform-e2e-*")
	if err != nil {
		slog.Error("testserver.tempdir_failed", "error", err)
		os.Exit(1)
	}
	dbPath := filepath.Join(dataDir, "school.sqlite")

	store, err := sqlite.Init(dbPath, true)
	if err != nil {
		slog.Error("testserver.database_failed", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	app := router.New(store, &storage.B2Storage{}, router.Options{
		CookieSecure:     false,
		TrustProxy:       false,
		LoginMaxAttempts: 1000,
		LoginWindow:      time.Minute,
		LoginBlock:       time.Second,
	})

	mux := http.NewServeMux()
	mux.Handle("/", app)
	mux.Handle("/static/", http.StripPrefix("/static/", staticFileServer()))

	addr := envOr("TEST_ADDR", "127.0.0.1:3999")
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("testserver.started", "addr", "http://"+addr, "db", dbPath)
	if err := server.ListenAndServe(); err != nil {
		slog.Error("testserver.server_failed", "error", err)
		os.Exit(1)
	}
}
