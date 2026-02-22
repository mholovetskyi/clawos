package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// LaunchRequest is the JSON body for POST /vms.
type LaunchRequest struct {
	Name         string `json:"name"`          // unique agent name (e.g. "agent-alpha")
	Model        string `json:"model"`         // AI model ID (e.g. "claude-haiku-4-5-20251001")
	MemMB        int    `json:"mem_mb"`        // memory in MB (default: 512)
	VCPUs        int    `json:"vcpus"`         // virtual CPUs (default: 1)
	APIKey       string `json:"api_key"`       // AI provider API key (written to /workspace/.env)
	WorkspaceDir string `json:"workspace_dir"` // override workspace dir (optional)
}

// VMStatus represents the lifecycle state of a VM.
type VMStatus string

const (
	VMStatusStarting VMStatus = "starting"
	VMStatusRunning  VMStatus = "running"
	VMStatusStopped  VMStatus = "stopped"
	VMStatusError    VMStatus = "error"
)

// VMRecord tracks a running or stopped Firecracker VM.
type VMRecord struct {
	Name         string    `json:"name"`
	ID           string    `json:"id"`            // UUID
	Model        string    `json:"model"`
	SocketPath   string    `json:"socket_path"`   // Firecracker API Unix socket
	PID          int       `json:"pid"`           // Firecracker process PID
	GatewayIP    string    `json:"gateway_ip"`    // VM's IP (e.g. 10.0.0.2)
	TapDevice    string    `json:"tap_device"`    // host tap interface name
	WorkspaceDir string    `json:"workspace_dir"` // path to workspace ext4 image
	Status       VMStatus  `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	StoppedAt    time.Time `json:"stopped_at,omitempty"`
	ErrorMsg     string    `json:"error,omitempty"`
}

// DaemonConfig holds runtime configuration from environment variables.
type DaemonConfig struct {
	VMStateDir        string // CLAWOS_VM_STATE_DIR        — directory for VM state JSON + FC sockets
	WorkspaceBase     string // CLAWOS_WORKSPACE_BASE      — base dir for workspace images
	ListenPort        int    // CLAWOS_LAUNCHER_PORT       — HTTP API port (default: 2080)
	BridgeName        string // CLAWOS_BRIDGE              — Linux bridge name (default: clawos-br0)
	BridgeIP          string // CLAWOS_BRIDGE_IP           — bridge host IP (default: 10.0.0.1)
	KernelPath        string // CLAWOS_AGENT_KERNEL        — path to vmlinux kernel image
	RootfsPath        string // CLAWOS_AGENT_ROOTFS        — path to agent rootfs ext4 image
	RootHash          string // CLAWOS_AGENT_ROOTHASH      — dm-verity root hash (empty = disabled)
	FirecrackerBin    string // FIRECRACKER_BIN            — path to firecracker binary
	InferenceProxyURL  string // CLAWOS_INFERENCE_PROXY_URL  — Phase 3: inference proxy URL injected into agent .env (empty = use cloud directly)
	SigningPubKeyHex   string // CLAWOS_SIGNING_PUBKEY       — Phase 3: hex Ed25519 public key for image signature verification (empty = disabled)
	SigningPubKeyFile  string // CLAWOS_SIGNING_PUBKEY_FILE  — Phase 3: path to file containing hex Ed25519 public key (overrides CLAWOS_SIGNING_PUBKEY)
	KernelSigPath      string // CLAWOS_KERNEL_SIG           — Phase 3: path to Ed25519 signature of the kernel image
	RootHashSigPath    string // CLAWOS_ROOTHASH_SIG         — Phase 3: path to Ed25519 signature of the dm-verity root hash
	PIDFilePath        string // CLAWOS_PID_FILE             — path written by vm-launcher so monitor-daemon can map PIDs → agent names (default: /run/clawos/vm-pids.txt)
}

// loadDaemonConfig reads configuration from environment variables with defaults.
func loadDaemonConfig() (*DaemonConfig, error) {
	cfg := &DaemonConfig{
		VMStateDir:        getEnv("CLAWOS_VM_STATE_DIR", "/var/lib/clawos/vms"),
		WorkspaceBase:     getEnv("CLAWOS_WORKSPACE_BASE", "/var/lib/clawos/workspaces"),
		BridgeName:        getEnv("CLAWOS_BRIDGE", "clawos-br0"),
		BridgeIP:          getEnv("CLAWOS_BRIDGE_IP", "10.0.0.1"),
		KernelPath:        getEnv("CLAWOS_AGENT_KERNEL", ""),
		RootfsPath:        getEnv("CLAWOS_AGENT_ROOTFS", ""),
		RootHash:          getEnv("CLAWOS_AGENT_ROOTHASH", ""),
		FirecrackerBin:    getEnv("FIRECRACKER_BIN", "firecracker"),
		InferenceProxyURL: getEnv("CLAWOS_INFERENCE_PROXY_URL", ""),
		SigningPubKeyHex:  getEnv("CLAWOS_SIGNING_PUBKEY", ""),
		SigningPubKeyFile: getEnv("CLAWOS_SIGNING_PUBKEY_FILE", ""),
		KernelSigPath:    getEnv("CLAWOS_KERNEL_SIG", ""),
		RootHashSigPath:  getEnv("CLAWOS_ROOTHASH_SIG", ""),
		PIDFilePath:      getEnv("CLAWOS_PID_FILE", "/run/clawos/vm-pids.txt"),
	}

	portStr := getEnv("CLAWOS_LAUNCHER_PORT", "2080")
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("invalid CLAWOS_LAUNCHER_PORT %q: %w", portStr, err)
	}
	cfg.ListenPort = port

	if cfg.KernelPath == "" {
		return nil, fmt.Errorf("CLAWOS_AGENT_KERNEL must be set to the vmlinux path")
	}
	if cfg.RootfsPath == "" {
		return nil, fmt.Errorf("CLAWOS_AGENT_ROOTFS must be set to the rootfs image path")
	}

	return cfg, nil
}

func getEnv(key, defaultVal string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return defaultVal
}
