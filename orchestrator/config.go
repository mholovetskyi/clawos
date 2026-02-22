package main

import (
	"os"
)

// DaemonConfig holds all configuration loaded from environment variables.
type DaemonConfig struct {
	// ListenAddr is the HTTP API listen address (default: :2081).
	ListenAddr string

	// DBPath is the path to the SQLite database file.
	DBPath string

	// LauncherURL is the vm-launcher base URL for resolving gateway IPs.
	LauncherURL string

	// VsockPort is the vsock host port to listen on for VM messages (default: 5000).
	VsockPort uint32
}

func loadConfig() DaemonConfig {
	return DaemonConfig{
		ListenAddr:  getEnv("CLAWOS_ORCHESTRATOR_ADDR", ":2081"),
		DBPath:      getEnv("CLAWOS_ORCHESTRATOR_DB", "/var/lib/clawos/orchestrator.db"),
		LauncherURL: getEnv("CLAWOS_LAUNCHER_URL", "http://localhost:2080"),
		VsockPort:   5000,
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
