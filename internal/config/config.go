// Package config loads runtime configuration from environment variables.
package config

import "os"

type Config struct {
	Addr   string // listen address
	DBPath string // SQLite file path
}

func Load() Config {
	return Config{
		Addr:   env("COMPTE_ADDR", ":8080"),
		DBPath: env("COMPTE_DB", "compte.db"),
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
