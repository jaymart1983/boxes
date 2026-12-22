package main

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	boxes "github.com/jaymart1983/boxes"
	"github.com/jaymart1983/boxes/internal/domain"
	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/db"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
	"github.com/jaymart1983/modular-web-app-platform/pkg/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	// Default APP_SLUG/APP_NAME for Boxes when omitted in env.
	if strings.TrimSpace(os.Getenv("APP_SLUG")) == "" {
		_ = os.Setenv("APP_SLUG", "boxes")
	}
	if strings.TrimSpace(os.Getenv("APP_NAME")) == "" {
		_ = os.Setenv("APP_NAME", "Boxes")
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	storage, err := domain.NewMediaStorage(cfg.MediaDir)
	if err != nil {
		logger.Error("media storage init failed", "err", err)
		os.Exit(1)
	}

	maxUploadMB := int64(1024)
	if raw := strings.TrimSpace(os.Getenv("MAX_UPLOAD_MB")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			maxUploadMB = v
		}
	}
	geminiModel := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if geminiModel == "" {
		geminiModel = "gemini-3.5-flash-lite"
	}
	aiAutoRaw := strings.ToLower(strings.TrimSpace(os.Getenv("AI_AUTO_ANALYZE")))
	aiAuto := aiAutoRaw != "0" && aiAutoRaw != "false" && aiAutoRaw != "no" && aiAutoRaw != "off"

	domSvc := domain.NewService(pool, cfg, domain.Options{
		MaxUploadBytes:     maxUploadMB << 20,
		GooglePlacesAPIKey: strings.TrimSpace(os.Getenv("GOOGLE_PLACES_API_KEY")),
		GeminiAPIKey:       cfg.GeminiAPIKey,
		GeminiModel:        geminiModel,
		AIAutoAnalyze:      aiAuto,
	}, storage)
	defer domSvc.Close()

	authStore := auth.NewPostgresStore(pool)
	authSvc := auth.NewService(cfg, authStore, nil)

	mcpStore := mcp.NewPostgresStore(pool)
	mcpSrv := mcp.NewServer(cfg, mcpStore, authSvc, authStore)
	domSvc.RegisterMCP(mcpSrv)

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	mcpSrv.RegisterRoutes(mux)
	domSvc.RegisterRoutes(mux, authSvc)

	var webFS fs.FS
	if customWebDir := strings.TrimSpace(os.Getenv("WEB_DIR")); customWebDir != "" {
		if st, err := os.Stat(customWebDir); err == nil && st.IsDir() {
			webFS = os.DirFS(customWebDir)
		}
	}
	if webFS == nil {
		if embedded, err := boxes.WebFS(); err == nil {
			webFS = embedded
		}
	}

	if err := server.ListenAndServe(ctx, server.Options{
		Config:          cfg,
		Mux:             mux,
		WebFS:           webFS,
		Logger:          logger,
		ExtraCSRFExempt: []string{"/api/uploads/t/", "/api/auth/dev-login"},
	}); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}
