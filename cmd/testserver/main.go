// Command testserver runs a deterministic copy of the application for browser
// tests. It uses a temporary SQLite database, the demo seed users, and no B2 or
// SMTP access.
package main

import (
	"fmt"
	"frontend/database/sqlite"
	"frontend/internal/router"
	"frontend/internal/telemetry"
	"frontend/storage"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// fakeMailer records the codes the application would have emailed. The browser
// suite reads them through the test-only /test/code endpoint.
type fakeMailer struct {
	mu           sync.Mutex
	verification map[string]string
	reset        map[string]string
	change       map[string]string
}

func newFakeMailer() *fakeMailer {
	return &fakeMailer{
		verification: make(map[string]string),
		reset:        make(map[string]string),
		change:       make(map[string]string),
	}
}

func (m *fakeMailer) SendVerificationEmail(toEmail, _ string, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verification[strings.ToLower(strings.TrimSpace(toEmail))] = code
	return nil
}

func (m *fakeMailer) SendPasswordResetEmail(toEmail, _ string, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reset[strings.ToLower(strings.TrimSpace(toEmail))] = code
	return nil
}

func (m *fakeMailer) SendAccountChangeEmail(toEmail, _ string, _ string, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.change[strings.ToLower(strings.TrimSpace(toEmail))] = code
	return nil
}

func (m *fakeMailer) code(email, kind string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	email = strings.ToLower(strings.TrimSpace(email))
	switch kind {
	case "reset":
		code, ok := m.reset[email]
		return code, ok
	case "change":
		code, ok := m.change[email]
		return code, ok
	default:
		code, ok := m.verification[email]
		return code, ok
	}
}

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

	mailer := newFakeMailer()
	app := router.New(store, &storage.B2Storage{}, router.Options{
		CookieSecure:     false,
		TrustProxy:       false,
		LoginMaxAttempts: 1000,
		LoginWindow:      time.Minute,
		LoginBlock:       time.Second,
		EmailSender:      mailer,
	})

	mux := http.NewServeMux()
	mux.Handle("/", app)
	mux.Handle("/static/", http.StripPrefix("/static/", staticFileServer()))

	// Test-only endpoint: returns the last code the fake mailer recorded.
	mux.HandleFunc("/test/code", func(w http.ResponseWriter, r *http.Request) {
		code, ok := mailer.code(r.URL.Query().Get("email"), r.URL.Query().Get("kind"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, code)
	})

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
