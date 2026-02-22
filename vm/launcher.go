package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Launcher manages Firecracker VM lifecycle.
type Launcher struct {
	cfg    *DaemonConfig
	store  *VMStore
	ipPool *IPPool
}

// NewLauncher creates a Launcher.
func NewLauncher(cfg *DaemonConfig, store *VMStore) *Launcher {
	return &Launcher{
		cfg:    cfg,
		store:  store,
		ipPool: NewIPPool(cfg.BridgeIP),
	}
}

// Launch spawns a new Firecracker VM for the given agent.
func (l *Launcher) Launch(req LaunchRequest) (*VMRecord, error) {
	// Validate name uniqueness
	if _, exists := l.store.GetByName(req.Name); exists {
		return nil, fmt.Errorf("agent %q already exists", req.Name)
	}

	// Apply defaults
	if req.MemMB <= 0 {
		req.MemMB = 512
	}
	if req.VCPUs <= 0 {
		req.VCPUs = 1
	}

	id := uuid.New().String()
	ip, err := l.ipPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("IP pool exhausted: %w", err)
	}

	rec := &VMRecord{
		ID:        id,
		Name:      req.Name,
		Model:     req.Model,
		GatewayIP: ip,
		TapDevice: "tap" + id[:8],
		Status:    VMStatusStarting,
		CreatedAt: time.Now(),
	}

	// Workspace directory for this agent
	workspaceDir := req.WorkspaceDir
	if workspaceDir == "" {
		workspaceDir = filepath.Join(l.cfg.WorkspaceBase, req.Name)
	}
	rec.WorkspaceDir = workspaceDir

	// VM socket directory
	vmDir := filepath.Join(l.cfg.VMStateDir, id)
	if err := os.MkdirAll(vmDir, 0750); err != nil {
		l.ipPool.Release(ip)
		return nil, fmt.Errorf("create VM dir: %w", err)
	}
	rec.SocketPath = filepath.Join(vmDir, "firecracker.sock")

	// Save record early so it's visible during setup
	if err := l.store.Save(rec); err != nil {
		return nil, fmt.Errorf("save initial record: %w", err)
	}

	// Phase 3: verify kernel + root hash signatures before booting
	if err := VerifyImages(l.cfg); err != nil {
		l.ipPool.Release(ip)
		_ = os.RemoveAll(vmDir)
		return nil, fmt.Errorf("image verification failed (refusing to boot): %w", err)
	}

	// Run launch sequence; clean up on failure
	if err := l.launchSequence(rec, req, vmDir, workspaceDir); err != nil {
		rec.Status = VMStatusError
		rec.ErrorMsg = err.Error()
		_ = l.store.Save(rec)
		_ = l.cleanup(rec)
		return nil, err
	}

	rec.Status = VMStatusRunning
	if err := l.store.Save(rec); err != nil {
		log.Printf("launcher: warning: failed to save running record for %s: %v", rec.Name, err)
	}

	// Refresh the PID file so monitor-daemon can map this Firecracker PID → agent name.
	if err := l.store.WritePIDFile(l.cfg.PIDFilePath); err != nil {
		log.Printf("launcher: warning: failed to write PID file %s: %v", l.cfg.PIDFilePath, err)
	}

	return rec, nil
}

func (l *Launcher) launchSequence(rec *VMRecord, req LaunchRequest, vmDir, workspaceDir string) error {
	// 1. Create workspace directory and disk images
	if err := os.MkdirAll(workspaceDir, 0750); err != nil {
		return fmt.Errorf("create workspace dir: %w", err)
	}

	runtimeImg := filepath.Join(vmDir, "runtime.img")
	workspaceImg := filepath.Join(workspaceDir, "workspace.img")

	if err := ensureExt4Image(runtimeImg, 512); err != nil { // 512 MB runtime /var
		return fmt.Errorf("create runtime image: %w", err)
	}
	if err := ensureExt4Image(workspaceImg, 2048); err != nil { // 2 GB workspace
		return fmt.Errorf("create workspace image: %w", err)
	}

	// 2. Write .env file to workspace with API key and inference proxy settings.
	// Phase 3: when an inference proxy is configured, agents route LLM calls
	// through it (ANTHROPIC_BASE_URL / OLLAMA_HOST) instead of hitting cloud
	// endpoints directly.
	{
		envPath := filepath.Join(workspaceDir, ".env")
		envContent := fmt.Sprintf("ANTHROPIC_API_KEY=%s\nOPENCLAW_MODEL=%s\n", req.APIKey, req.Model)
		if l.cfg.InferenceProxyURL != "" {
			// Anthropic-compatible clients honour ANTHROPIC_BASE_URL.
			envContent += fmt.Sprintf("ANTHROPIC_BASE_URL=%s\n", l.cfg.InferenceProxyURL)
			// Ollama clients honour OLLAMA_HOST.
			envContent += fmt.Sprintf("OLLAMA_HOST=%s\n", l.cfg.InferenceProxyURL)
		}
		if err := os.WriteFile(envPath, []byte(envContent), 0600); err != nil {
			return fmt.Errorf("write .env: %w", err)
		}
	}

	// 3. Create tap device and attach to bridge
	if err := l.createTap(rec.TapDevice); err != nil {
		return fmt.Errorf("create tap: %w", err)
	}

	// 4. Start Firecracker process
	cmd := exec.Command(l.cfg.FirecrackerBin, "--api-sock", rec.SocketPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start firecracker: %w", err)
	}
	rec.PID = cmd.Process.Pid

	// Detach from parent — Firecracker manages its own lifecycle
	go func() { _ = cmd.Wait() }()

	// 5. Wait for Firecracker socket to be available
	if err := waitForSocket(rec.SocketPath, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("firecracker socket not ready: %w", err)
	}

	fc := firecrackerClient(rec.SocketPath)

	// 6. Configure machine
	if err := fcPUT(fc, "/machine-config", map[string]interface{}{
		"vcpu_count":   req.VCPUs,
		"mem_size_mib": req.MemMB,
		"ht_enabled":   false,
	}); err != nil {
		return fmt.Errorf("PUT /machine-config: %w", err)
	}

	// 7. Boot source — kernel + boot args
	bootArgs := buildBootArgs(rec.GatewayIP, l.cfg.BridgeIP, l.cfg.RootHash)
	if err := fcPUT(fc, "/boot-source", map[string]interface{}{
		"kernel_image_path": l.cfg.KernelPath,
		"boot_args":         bootArgs,
	}); err != nil {
		return fmt.Errorf("PUT /boot-source: %w", err)
	}

	// 8. Drives: rootfs (read-only), runtime /var (read-write), workspace (read-write)
	if err := fcPUT(fc, "/drives/rootfs", map[string]interface{}{
		"drive_id":       "rootfs",
		"path_on_host":   l.cfg.RootfsPath,
		"is_root_device": true,
		"is_read_only":   true,
	}); err != nil {
		return fmt.Errorf("PUT /drives/rootfs: %w", err)
	}
	if err := fcPUT(fc, "/drives/runtime", map[string]interface{}{
		"drive_id":       "runtime",
		"path_on_host":   runtimeImg,
		"is_root_device": false,
		"is_read_only":   false,
	}); err != nil {
		return fmt.Errorf("PUT /drives/runtime: %w", err)
	}
	if err := fcPUT(fc, "/drives/workspace", map[string]interface{}{
		"drive_id":       "workspace",
		"path_on_host":   workspaceImg,
		"is_root_device": false,
		"is_read_only":   false,
	}); err != nil {
		return fmt.Errorf("PUT /drives/workspace: %w", err)
	}

	// 9. Network interface
	guestMAC := fmt.Sprintf("AA:FC:00:00:%02x:%02x", ipOctet(rec.GatewayIP, 2), ipOctet(rec.GatewayIP, 3))
	if err := fcPUT(fc, "/network-interfaces/eth0", map[string]interface{}{
		"iface_id":        "eth0",
		"guest_mac":       guestMAC,
		"host_dev_name":   rec.TapDevice,
	}); err != nil {
		return fmt.Errorf("PUT /network-interfaces/eth0: %w", err)
	}

	// 10. Start the VM
	if err := fcPUT(fc, "/actions", map[string]interface{}{
		"action_type": "InstanceStart",
	}); err != nil {
		return fmt.Errorf("PUT /actions InstanceStart: %w", err)
	}

	// 11. Wait for OpenClaw gateway health check
	gatewayURL := fmt.Sprintf("http://%s:18789/health", rec.GatewayIP)
	if err := waitForHTTP(gatewayURL, 30*time.Second); err != nil {
		return fmt.Errorf("gateway not healthy after 30s: %w", err)
	}

	log.Printf("launcher: VM %s (%s) running, gateway at %s:18789", rec.Name, rec.ID[:8], rec.GatewayIP)
	return nil
}

// Stop shuts down a VM by name or ID.
func (l *Launcher) Stop(nameOrID string) error {
	rec, ok := l.store.GetByName(nameOrID)
	if !ok {
		rec2, ok2 := l.store.Get(nameOrID)
		if !ok2 {
			return fmt.Errorf("VM %q not found", nameOrID)
		}
		rec = rec2
	}

	if rec.Status == VMStatusStopped {
		return nil
	}

	// Attempt orderly shutdown via Firecracker API
	fc := firecrackerClient(rec.SocketPath)
	_ = fcPUT(fc, "/actions", map[string]interface{}{"action_type": "SendCtrlAltDel"})

	// Wait up to 10s for process to exit
	for i := 0; i < 20; i++ {
		if !processExists(rec.PID) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Force kill if still running
	if rec.PID > 0 && processExists(rec.PID) {
		proc, err := os.FindProcess(rec.PID)
		if err == nil {
			_ = proc.Kill()
		}
	}

	_ = l.cleanup(rec)

	rec.Status = VMStatusStopped
	rec.StoppedAt = time.Now()
	_ = l.store.Save(rec)
	l.ipPool.Release(rec.GatewayIP)

	// Remove this VM's PID from the file so monitor-daemon stops tracking it.
	if err := l.store.WritePIDFile(l.cfg.PIDFilePath); err != nil {
		log.Printf("launcher: warning: failed to update PID file after stop: %v", err)
	}

	log.Printf("launcher: VM %s stopped", rec.Name)
	return nil
}

func (l *Launcher) cleanup(rec *VMRecord) error {
	// Remove tap device
	if rec.TapDevice != "" {
		_ = exec.Command("ip", "link", "delete", rec.TapDevice).Run()
	}
	// Remove Firecracker socket directory
	vmDir := filepath.Join(l.cfg.VMStateDir, rec.ID)
	return os.RemoveAll(vmDir)
}

func (l *Launcher) createTap(tapName string) error {
	// Create tap device
	if err := exec.Command("ip", "tuntap", "add", "dev", tapName, "mode", "tap").Run(); err != nil {
		return fmt.Errorf("ip tuntap add %s: %w", tapName, err)
	}
	// Attach to bridge
	if err := exec.Command("ip", "link", "set", tapName, "master", l.cfg.BridgeName).Run(); err != nil {
		return fmt.Errorf("ip link set %s master %s: %w", tapName, l.cfg.BridgeName, err)
	}
	// Bring up
	return exec.Command("ip", "link", "set", tapName, "up").Run()
}

// ── Firecracker REST API helpers ───────────────────────────────────────────

// firecrackerClient returns an *http.Client that communicates over a Unix socket.
func firecrackerClient(socketPath string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			},
		},
		Timeout: 10 * time.Second,
	}
}

// fcPUT makes a PUT request to the Firecracker REST API.
// Firecracker responds with 204 No Content on success.
func fcPUT(client *http.Client, path string, body interface{}) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("firecracker %s returned %d", path, resp.StatusCode)
	}
	return nil
}

// ── Helper functions ───────────────────────────────────────────────────────

func buildBootArgs(vmIP, gatewayIP, rootHash string) string {
	args := []string{
		"console=ttyS0",
		"noapic",
		"reboot=k",
		"panic=1",
		"pci=off",
		fmt.Sprintf("ip=%s::%s:255.255.255.0::eth0:off", vmIP, gatewayIP),
	}
	if rootHash != "" {
		// dm-verity: root device is dm-0, verity params in cmdline
		args = append(args, "root=/dev/dm-0")
		args = append(args, fmt.Sprintf("dm-mod.create=\"0 $(blockdev --getsz /dev/vda) verity 1 /dev/vda /dev/vda 4096 4096 $(( $(blockdev --getsz /dev/vda) / 8 )) 0 sha256 %s -\"", rootHash))
	} else {
		args = append(args, "root=/dev/vda")
		args = append(args, "rootflags=ro")
	}
	return strings.Join(args, " ")
}

func ensureExt4Image(path string, sizeMB int) error {
	if _, err := os.Stat(path); err == nil {
		return nil // already exists
	}
	// Create sparse file
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := f.Truncate(int64(sizeMB) * 1024 * 1024); err != nil {
		f.Close()
		return err
	}
	f.Close()
	// Format as ext4
	return exec.Command("mkfs.ext4", "-F", path).Run()
}

func waitForSocket(socketPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socketPath); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("socket %s not available after %s", socketPath, timeout)
}

func waitForHTTP(url string, timeout time.Duration) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil && resp.StatusCode < 500 {
			resp.Body.Close()
			return nil
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("HTTP %s not ready after %s", url, timeout)
}

func processExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// On Linux, FindProcess always succeeds; send signal 0 to check existence
	return proc.Signal(nil) == nil
}

func ipOctet(ip string, index int) int {
	parts := strings.Split(ip, ".")
	if index >= len(parts) {
		return 0
	}
	n, _ := strconv.Atoi(parts[index])
	return n
}

// ── IP Pool ────────────────────────────────────────────────────────────────

// IPPool manages VM IP allocation within 10.0.0.2–254.
type IPPool struct {
	mu        sync.Mutex
	allocated map[string]bool
	prefix    string // e.g. "10.0.0"
}

func NewIPPool(bridgeIP string) *IPPool {
	parts := strings.Split(bridgeIP, ".")
	prefix := strings.Join(parts[:3], ".")
	return &IPPool{
		allocated: make(map[string]bool),
		prefix:    prefix,
	}
}

func (p *IPPool) Allocate() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 2; i <= 254; i++ {
		ip := fmt.Sprintf("%s.%d", p.prefix, i)
		if !p.allocated[ip] {
			p.allocated[ip] = true
			return ip, nil
		}
	}
	return "", fmt.Errorf("no IPs available in pool")
}

func (p *IPPool) Release(ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.allocated, ip)
}
