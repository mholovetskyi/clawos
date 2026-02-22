package main

import "os"

// Config holds environment-driven configuration for the control plane.
type Config struct {
	// HTTP listen address (default: :8080)
	ListenAddr string

	// Upstream service URLs
	LauncherURL      string
	OrchestratorURL  string
	IdentityURL      string

	// eBPF audit log directory (JSONL files)
	EBPFLogDir string

	// Skill registry directory (manifests)
	SkillRegistryDir string
}

func loadConfig() Config {
	return Config{
		ListenAddr:       getEnv("CLAWOS_CONTROLPLANE_ADDR", ":8080"),
		LauncherURL:      getEnv("CLAWOS_LAUNCHER_URL", "http://localhost:2080"),
		OrchestratorURL:  getEnv("CLAWOS_ORCHESTRATOR_URL", "http://localhost:2081"),
		IdentityURL:      getEnv("CLAWOS_IDENTITY_URL", "http://localhost:2082"),
		EBPFLogDir:       getEnv("CLAWOS_EBPF_LOG_DIR", "/var/log/clawos/ebpf"),
		SkillRegistryDir: getEnv("CLAWOS_SKILL_REGISTRY_DIR", "/var/lib/clawos/skills"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
