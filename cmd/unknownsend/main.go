package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/YoussTech-Gn/unknownsend/internal/app"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := app.ConfigFromEnv()
	if err != nil {
		log.Error("configuration is incomplete")
		os.Exit(1)
	}
	service, err := app.Open(context.Background(), cfg, log)
	if err != nil {
		log.Error("service could not start")
		os.Exit(1)
	}
	defer service.Close()
	log.Info("listening", "addr", cfg.Listen)
	if err := http.ListenAndServe(cfg.Listen, service.Handler()); err != nil {
		log.Error("server stopped")
		os.Exit(1)
	}
}
