package main

import (
	"log/slog"
	"os"

	"github.com/LoopLip/GoBank/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	logger.Info("configuration loaded", "environment", cfg.Environment, "port", cfg.HTTP.Port)
}
