package main

import "os"

// Config holds all environment-driven configuration for the identity manager.
type Config struct {
	// HTTP listen address (default: :2082)
	ListenAddr string

	// SQLite database path
	DBPath string

	// Path to the Ed25519 signing private key (PEM).
	// Generated automatically on first start if absent.
	SigningKeyPath string

	// Master key for AES-256-GCM encryption of stored agent keys.
	// Priority order (first non-empty value wins):
	//   1. CLAWOS_MASTER_KEY      — hex-encoded 32 bytes (64 hex chars) in env
	//   2. CLAWOS_MASTER_KEY_PATH — path to file containing the hex key
	// If neither env var nor file exists, a new random key is generated and
	// written to MasterKeyPath so it persists across restarts.
	// An ephemeral (in-memory-only) master key is never generated — that would
	// silently invalidate all stored agent keys on every restart.
	MasterKey     string
	MasterKeyPath string

	// SAML SP configuration (optional — service disabled if MetadataURL is empty)
	SAMLMetadataURL string
	SAMLEntityID    string
	SAMLCertPath    string
	SAMLKeyPath     string // RSA-2048 PEM (SAML requires RSA, not Ed25519)

	// OIDC RP configuration (optional — disabled if Issuer is empty)
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
}

func loadConfig() Config {
	return Config{
		ListenAddr:       getEnv("CLAWOS_IDENTITY_ADDR", ":2082"),
		DBPath:           getEnv("CLAWOS_IDENTITY_DB", "/var/lib/clawos/identity.db"),
		SigningKeyPath:   getEnv("CLAWOS_SIGNING_KEY_PATH", "/var/lib/clawos/signing.key"),
		MasterKey:        os.Getenv("CLAWOS_MASTER_KEY"),
		MasterKeyPath:    getEnv("CLAWOS_MASTER_KEY_PATH", "/var/lib/clawos/master.key"),
		SAMLMetadataURL: os.Getenv("CLAWOS_SAML_METADATA_URL"),
		SAMLEntityID:    getEnv("CLAWOS_SAML_ENTITY_ID", "https://clawos.local/saml"),
		SAMLCertPath:    os.Getenv("CLAWOS_SAML_CERT_PATH"),
		SAMLKeyPath:     os.Getenv("CLAWOS_SAML_KEY_PATH"),
		OIDCIssuer:       os.Getenv("CLAWOS_OIDC_ISSUER"),
		OIDCClientID:     os.Getenv("CLAWOS_OIDC_CLIENT_ID"),
		OIDCClientSecret: os.Getenv("CLAWOS_OIDC_CLIENT_SECRET"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
