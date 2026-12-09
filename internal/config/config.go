// Package config loads runtime configuration from environment variables.
package config

import "os"

type Config struct {
	Addr   string // listen address
	DBPath string // SQLite file path
	// SecureCookie marks the session cookie Secure (HTTPS only). Set
	// COMPTE_SECURE_COOKIE=1 when serving behind HTTPS.
	SecureCookie bool
	// BanguatURL overrides the Banco de Guatemala web service endpoint
	// (COMPTE_BANGUAT_URL); empty uses the official one.
	BanguatURL string
	// ECBURL overrides the European Central Bank daily rates feed
	// (COMPTE_ECB_URL); empty uses the official one.
	ECBURL string
}

func Load() Config {
	return Config{
		Addr:         env("COMPTE_ADDR", ":8080"),
		DBPath:       env("COMPTE_DB", "compte.db"),
		SecureCookie: env("COMPTE_SECURE_COOKIE", "") == "1",
		BanguatURL:   env("COMPTE_BANGUAT_URL", ""),
		ECBURL:       env("COMPTE_ECB_URL", ""),
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
