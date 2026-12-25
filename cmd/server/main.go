package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	rootcontent "github.com/dtavana/personal-website/content"
	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/content"
	"github.com/dtavana/personal-website/internal/store"
	"github.com/dtavana/personal-website/web"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	port := envOr("PORT", "8080")
	internalPort := envOr("INTERNAL_PORT", "8081")
	internalToken := os.Getenv("INTERNAL_API_TOKEN")
	version := envOr("APP_VERSION", "dev")

	if internalToken == "" {
		logger.Warn("INTERNAL_API_TOKEN not set; internal API will reject all requests")
	}

	portfolio, err := content.Load(rootcontent.FS)
	if err != nil {
		logger.Error("failed to load embedded content", "error", err)
		os.Exit(1)
	}

	staticFS, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		logger.Error("failed to mount embedded web/dist", "error", err)
		os.Exit(1)
	}

	// Future CloudNativePG hook: inspect os.Getenv("DATABASE_URL") here and
	// return a pgx-backed store implementing store.Store.
	db := store.NewMemoryStore()
	defer db.Close()

	cfg := api.Config{
		Version:          version,
		InternalAPIToken: internalToken,
		Portfolio:        portfolio,
		Store:            db,
		Logger:           logger,
		StaticFS:         staticFS,
	}

	publicSrv := &http.Server{
		Addr:              ":" + port,
		Handler:           api.NewPublicRouter(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	internalSrv := &http.Server{
		Addr:              ":" + internalPort,
		Handler:           api.NewInternalRouter(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		logger.Info("public server starting", "addr", publicSrv.Addr, "version", version)
		errCh <- publicSrv.ListenAndServe()
	}()
	go func() {
		logger.Info("internal server starting", "addr", internalSrv.Addr, "version", version)
		errCh <- internalSrv.ListenAndServe()
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = publicSrv.Shutdown(shutdownCtx)
			_ = internalSrv.Shutdown(shutdownCtx)
			os.Exit(1)
		}
	case <-sigCtx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := publicSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("public graceful shutdown error", "error", err)
		}
		if err := internalSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("internal graceful shutdown error", "error", err)
		}
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
