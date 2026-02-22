package main

import (
	"os"
	"strconv"
)

// Config holds inference-proxy runtime configuration from environment variables.
type Config struct {
	ListenAddr      string // CLAWOS_PROXY_ADDR           — listen address (default: 10.0.0.1:11435)
	OllamaURL       string // CLAWOS_OLLAMA_URL            — Ollama backend URL
	AnthropicAPIURL string // CLAWOS_ANTHROPIC_URL         — Anthropic API base URL
	DBPath          string // CLAWOS_PROXY_DB              — SQLite DB path for usage tracking
	RateLimitRPM    int    // CLAWOS_PROXY_RATE_LIMIT_RPM  — per-agent request rate limit (req/min)
	AuditLogDir     string // CLAWOS_OUTPUT_DIR            — directory for JSONL audit log
}

func loadConfig() *Config {
	return &Config{
		ListenAddr:      getEnv("CLAWOS_PROXY_ADDR", "10.0.0.1:11435"),
		OllamaURL:       getEnv("CLAWOS_OLLAMA_URL", "http://127.0.0.1:11434"),
		AnthropicAPIURL: getEnv("CLAWOS_ANTHROPIC_URL", "https://api.anthropic.com"),
		DBPath:          getEnv("CLAWOS_PROXY_DB", "/var/lib/clawos/proxy.db"),
		RateLimitRPM:    getEnvInt("CLAWOS_PROXY_RATE_LIMIT_RPM", 60),
		AuditLogDir:     getEnv("CLAWOS_OUTPUT_DIR", "/var/log/clawos/ebpf"),
	}
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
