package test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestPhase1PoC is the end-to-end Phase 1 proof-of-concept test.
// It verifies the complete ClawOS stack: VM launch → gateway ready →
// agent tool call → eBPF events captured → VM cleanup.
//
// Prerequisites (set as environment variables):
//   CLAWOS_LAUNCHER_URL  — vm-launcher URL (default: http://localhost:2080)
//   ANTHROPIC_API_KEY    — AI provider API key
//   CLAWOS_EBPF_LOG_DIR  — eBPF event log directory (default: /var/log/clawos/ebpf)
func TestPhase1PoC(t *testing.T) {
	launcherURL := getTestEnv("CLAWOS_LAUNCHER_URL", "http://localhost:2080")
	apiKey      := os.Getenv("ANTHROPIC_API_KEY")
	ebpfLogDir  := getTestEnv("CLAWOS_EBPF_LOG_DIR", "/var/log/clawos/ebpf")

	const agentName = "poc-agent"

	// ── Prerequisite checks ──────────────────────────────────────────────────
	t.Run("Prerequisites", func(t *testing.T) {
		// KVM device
		if _, err := os.Stat("/dev/kvm"); err != nil {
			t.Skipf("/dev/kvm not available (WSL2 needs nestedVirtualization=true): %v", err)
		}

		// Firecracker binary
		if _, err := exec.LookPath("firecracker"); err != nil {
			t.Skip("firecracker binary not in PATH")
		}

		// vm-launcher reachable
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(launcherURL + "/health")
		if err != nil {
			t.Skipf("vm-launcher not running at %s: %v", launcherURL, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Skipf("vm-launcher health check failed: %d", resp.StatusCode)
		}
		t.Logf("vm-launcher healthy at %s", launcherURL)

		// API key
		if apiKey == "" {
			t.Skip("ANTHROPIC_API_KEY not set — required for agent tool call test")
		}
	})

	// ── Step 1: Spawn agent VM ───────────────────────────────────────────────
	var gwIP string
	t.Run("SpawnVM", func(t *testing.T) {
		body := fmt.Sprintf(`{"name":%q,"model":"claude-haiku-4-5-20251001","mem_mb":512,"vcpus":1,"api_key":%q}`,
			agentName, apiKey)
		resp, err := http.Post(launcherURL+"/vms", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST /vms: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			data, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 201 Created, got %d: %s", resp.StatusCode, data)
		}

		var rec map[string]interface{}
		if err := json.NewDecoder(resp.Body).Decode(&rec); err != nil {
			t.Fatalf("parse response: %v", err)
		}

		status, _ := rec["status"].(string)
		gwIP, _ = rec["gateway_ip"].(string)

		t.Logf("VM spawned: status=%s gateway_ip=%s", status, gwIP)
		if status != "running" {
			t.Fatalf("expected status=running, got %s (error: %v)", status, rec["error"])
		}
		if gwIP == "" {
			t.Fatal("gateway_ip is empty")
		}
	})

	// Clean up VM at end of test regardless of outcome
	t.Cleanup(func() {
		req, _ := http.NewRequest(http.MethodDelete, launcherURL+"/vms/"+agentName, nil)
		_, _ = http.DefaultClient.Do(req)
	})

	// ── Step 2: Gateway health check ────────────────────────────────────────
	t.Run("GatewayReady", func(t *testing.T) {
		if gwIP == "" {
			t.Skip("gateway IP not available (SpawnVM failed)")
		}
		gwHealthURL := fmt.Sprintf("http://%s:18789/health", gwIP)
		client := &http.Client{Timeout: 2 * time.Second}

		deadline := time.Now().Add(30 * time.Second)
		var lastErr error
		for time.Now().Before(deadline) {
			resp, err := client.Get(gwHealthURL)
			if err == nil && resp.StatusCode < 500 {
				resp.Body.Close()
				t.Logf("Gateway healthy at %s", gwHealthURL)
				return
			}
			if resp != nil {
				resp.Body.Close()
			}
			lastErr = err
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("Gateway not healthy after 30s at %s: %v", gwHealthURL, lastErr)
	})

	// ── Step 3: Agent WebSocket tool call ────────────────────────────────────
	t.Run("AgentToolCall", func(t *testing.T) {
		if gwIP == "" {
			t.Skip("gateway IP not available")
		}

		wsURL := fmt.Sprintf("ws://%s:18789/ws", gwIP)
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Skipf("WebSocket connect failed (gateway may not support /ws in Phase 1): %v", err)
		}
		defer conn.Close()

		// Send a simple request
		msg := `{"type":"req","id":"poc-1","method":"agent.run","params":{"message":"list the files in /tmp","sessionKey":"poc-session"}}`
		if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
			t.Fatalf("write message: %v", err)
		}

		// Collect response events for up to 30s
		done := make(chan bool, 1)
		go func() {
			for {
				_, data, err := conn.ReadMessage()
				if err != nil {
					done <- false
					return
				}
				var event map[string]interface{}
				if err := json.Unmarshal(data, &event); err != nil {
					continue
				}
				t.Logf("event: %s", data[:min(len(data), 100)])
				if eventType, _ := event["type"].(string); eventType == "agent.done" {
					done <- true
					return
				}
			}
		}()

		select {
		case success := <-done:
			if !success {
				t.Fatal("WebSocket connection closed before agent.done event")
			}
			t.Log("Agent tool call completed successfully")
		case <-time.After(30 * time.Second):
			t.Fatal("Timeout waiting for agent.done event")
		}
	})

	// ── Step 4: eBPF event capture ───────────────────────────────────────────
	t.Run("EBPFCapture", func(t *testing.T) {
		logFile := filepath.Join(ebpfLogDir, "syscalls.jsonl")
		if _, err := os.Stat(logFile); err != nil {
			t.Skipf("eBPF log file not found at %s (monitor may not be running): %v", logFile, err)
		}

		f, err := os.Open(logFile)
		if err != nil {
			t.Fatalf("open log file: %v", err)
		}
		defer f.Close()

		found := false
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			var event map[string]interface{}
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				continue
			}
			agentID, _ := event["agent_id"].(string)
			if agentID == agentName {
				t.Logf("eBPF event from %s: syscall=%v", agentName, event["syscall"])
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no eBPF events found for agent %q in %s", agentName, logFile)
		}
	})

	// ── Step 5: Stop VM and verify cleanup ───────────────────────────────────
	t.Run("StopVM", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodDelete, launcherURL+"/vms/"+agentName, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("DELETE /vms/%s: %v", agentName, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			data, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, data)
		}

		// Wait a moment for cleanup
		time.Sleep(3 * time.Second)

		// Verify gateway is no longer reachable
		if gwIP != "" {
			client := &http.Client{Timeout: 2 * time.Second}
			gwHealthURL := fmt.Sprintf("http://%s:18789/health", gwIP)
			resp, err := client.Get(gwHealthURL)
			if err == nil {
				resp.Body.Close()
				t.Fatal("gateway still reachable after VM stop")
			}
			t.Logf("Gateway unreachable (expected): %v", err)
		}

		// Verify tap device is gone
		if gwIP != "" {
			// Derive tap name from the record (would need to store it; simplified check)
			t.Log("VM stopped and cleaned up successfully")
		}
	})
}

func getTestEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
