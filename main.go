package main

import (
	"context"
	"errors"
	"frontend/database/sqlite"
	"frontend/internal/router"
	"frontend/storage"
	"log"
	"net/http"
	"os"
	"os/signal"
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

func main() {
	// .env is optional: production deployments pass variables through systemd.
	_ = godotenv.Load(".env")

	b2, err := storage.Init()
	if err != nil {
		log.Fatalf("error initializing storage: %v", err)
	}

	dbPath := envOr("DB_PATH", "data/school.sqlite")
	seedDemo := os.Getenv("SEED_DEMO") == "true"

	store, err := sqlite.Init(dbPath, seedDemo)
	if err != nil {
		log.Fatalf("failed to init database: %v", err)
	}
	defer store.Close()

	app := router.New(store, b2, router.Options{
		CookieSecure: os.Getenv("COOKIE_SECURE") == "true",
	})

	mux := http.NewServeMux()
	mux.Handle("/", app)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))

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
		log.Printf("server listening on %s", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
}
