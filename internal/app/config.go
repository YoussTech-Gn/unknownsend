package app

import (
	"errors"
	"os"
)

// Config is read from the environment. Secrets stay in this struct and are
// never written to logs by this package.
type Config struct {
	Listen        string
	DatabaseURL   string
	AppSecret     string
	VerifyToken   string
	InventoryURL  string
	ProviderURL   string
	ProviderToken string
	ProviderPhone string
	DispatchPath  string
}

// ConfigFromEnv loads configuration. Every required variable must be set.
// UNKNOWNSEND_VERIFY_TOKEN is optional: without it GET /webhook is refused and the
// provider cannot verify the endpoint.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		Listen:        envOr("UNKNOWNSEND_LISTEN", "127.0.0.1:8080"),
		DatabaseURL:   os.Getenv("UNKNOWNSEND_DATABASE_URL"),
		AppSecret:     os.Getenv("UNKNOWNSEND_APP_SECRET"),
		VerifyToken:   os.Getenv("UNKNOWNSEND_VERIFY_TOKEN"),
		InventoryURL:  os.Getenv("UNKNOWNSEND_INVENTORY_URL"),
		ProviderURL:   os.Getenv("UNKNOWNSEND_PROVIDER_URL"),
		ProviderToken: os.Getenv("UNKNOWNSEND_PROVIDER_TOKEN"),
		ProviderPhone: os.Getenv("UNKNOWNSEND_PROVIDER_PHONE_ID"),
		DispatchPath:  envOr("UNKNOWNSEND_DISPATCH_PATH", "attempts.json"),
	}
	switch {
	case cfg.DatabaseURL == "":
		return Config{}, errors.New("UNKNOWNSEND_DATABASE_URL is empty")
	case cfg.AppSecret == "":
		return Config{}, errors.New("UNKNOWNSEND_APP_SECRET is empty")
	case cfg.InventoryURL == "":
		return Config{}, errors.New("UNKNOWNSEND_INVENTORY_URL is empty")
	case cfg.ProviderURL == "":
		return Config{}, errors.New("UNKNOWNSEND_PROVIDER_URL is empty")
	case cfg.ProviderToken == "":
		return Config{}, errors.New("UNKNOWNSEND_PROVIDER_TOKEN is empty")
	case cfg.ProviderPhone == "":
		return Config{}, errors.New("UNKNOWNSEND_PROVIDER_PHONE_ID is empty")
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
