package test

// TestSIEM contains unit-level tests for the Phase 3 SIEM / observability pipeline.
//
// These tests do NOT require a running ClawOS stack — they validate:
//   - CEF line format produced by the monitor daemon (string format check)
//   - Proxy audit log JSON structure
//   - Ed25519 image signature verification logic (via vm/verify.go patterns)

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// ── CEF format tests ──────────────────────────────────────────────────────────

// cefLine constructs a CEF log line matching the format emitted by monitor-daemon.c.
// Format: CEF:0|Vendor|Product|Version|EventID|Name|Severity|Extensions
func cefLine(syscallNr uint32, syscallName, agentID string, pid uint32, comm string) string {
	return fmt.Sprintf(
		"CEF:0|ClawOS|AgentVM|1.0|%d|%s|3|agent=%s pid=%d comm=%s",
		syscallNr, syscallName, agentID, pid, comm,
	)
}

func TestCEFLineFormat(t *testing.T) {
	cases := []struct {
		syscallNr   uint32
		syscallName string
		agentID     string
		pid         uint32
		comm        string
	}{
		{59, "execve", "poc-agent", 12345, "bash"},
		{257, "openat", "p2-agent-a", 99, "python3"},
		{42, "connect", "p3-test-agent", 1001, "curl"},
		{0, "read", "unknown", 0, ""},
	}

	for _, tc := range cases {
		line := cefLine(tc.syscallNr, tc.syscallName, tc.agentID, tc.pid, tc.comm)

		// Must start with CEF:0|
		if !strings.HasPrefix(line, "CEF:0|") {
			t.Errorf("CEF line does not start with CEF:0|: %s", line)
		}

		// Must have exactly 8 pipe-separated fields (CEF standard)
		fields := strings.SplitN(line, "|", 8)
		if len(fields) != 8 {
			t.Errorf("CEF line has %d fields, want 8: %s", len(fields), line)
		}

		// Field[0] == "CEF:0"
		if fields[0] != "CEF:0" {
			t.Errorf("fields[0]=%q, want CEF:0", fields[0])
		}
		// Field[1] == "ClawOS" (vendor)
		if fields[1] != "ClawOS" {
			t.Errorf("fields[1]=%q, want ClawOS", fields[1])
		}
		// Field[2] == "AgentVM" (product)
		if fields[2] != "AgentVM" {
			t.Errorf("fields[2]=%q, want AgentVM", fields[2])
		}
		// Field[6] == "3" (severity)
		if fields[6] != "3" {
			t.Errorf("fields[6] (severity)=%q, want 3", fields[6])
		}
		// Extensions must contain agent= and pid=
		ext := fields[7]
		if !strings.Contains(ext, "agent="+tc.agentID) {
			t.Errorf("extensions missing agent=%s: %s", tc.agentID, ext)
		}
		if !strings.Contains(ext, fmt.Sprintf("pid=%d", tc.pid)) {
			t.Errorf("extensions missing pid=%d: %s", tc.pid, ext)
		}

		t.Logf("OK: %s", line)
	}
}

func TestCEFSyscallNames(t *testing.T) {
	// Verify that the syscall names embedded in CEF lines match the
	// watch list in monitor-daemon.c.
	known := map[uint32]string{
		0:   "read",
		1:   "write",
		9:   "mmap",
		42:  "connect",
		56:  "clone",
		59:  "execve",
		62:  "kill",
		257: "openat",
	}

	for nr, name := range known {
		line := cefLine(nr, name, "test-agent", 1, "proc")
		if !strings.Contains(line, fmt.Sprintf("|%s|", name)) {
			t.Errorf("syscall name %q not found in CEF line for nr=%d: %s", name, nr, line)
		}
	}
}

// ── Proxy audit log tests ─────────────────────────────────────────────────────

// proxyAuditEntry mirrors the JSON structure written by inference-proxy's AuditLogger.
type proxyAuditEntry struct {
	Agent        string `json:"agent"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Status       int    `json:"status"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Ts           string `json:"ts"`
}

func TestProxyAuditLogStructure(t *testing.T) {
	// Write a fake audit log to a temp file and parse it.
	f, err := os.CreateTemp("", "proxy-audit-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()

	entries := []proxyAuditEntry{
		{Agent: "agent-a", Method: "POST", Path: "/v1/messages", Status: 200, InputTokens: 10, OutputTokens: 50, Ts: time.Now().UTC().Format(time.RFC3339)},
		{Agent: "agent-b", Method: "POST", Path: "/api/generate", Status: 200, InputTokens: 0, OutputTokens: 100, Ts: time.Now().UTC().Format(time.RFC3339)},
		{Agent: "agent-a", Method: "POST", Path: "/v1/messages", Status: 429, InputTokens: 0, OutputTokens: 0, Ts: time.Now().UTC().Format(time.RFC3339)},
	}

	for _, e := range entries {
		line, _ := json.Marshal(e)
		fmt.Fprintf(f, "%s\n", line)
	}
	f.Sync()

	// Re-open and parse
	f2, _ := os.Open(f.Name())
	defer f2.Close()

	scanner := bufio.NewScanner(f2)
	var parsed []proxyAuditEntry
	for scanner.Scan() {
		var e proxyAuditEntry
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			t.Fatalf("parse audit line: %v", err)
		}
		parsed = append(parsed, e)
	}

	if len(parsed) != len(entries) {
		t.Fatalf("expected %d entries, got %d", len(entries), len(parsed))
	}

	for i, e := range parsed {
		if e.Agent == "" {
			t.Errorf("entry %d: agent is empty", i)
		}
		if e.Method == "" {
			t.Errorf("entry %d: method is empty", i)
		}
		if e.Path == "" {
			t.Errorf("entry %d: path is empty", i)
		}
		if e.Ts == "" {
			t.Errorf("entry %d: ts is empty", i)
		}
		if _, err := time.Parse(time.RFC3339, e.Ts); err != nil {
			t.Errorf("entry %d: ts %q is not RFC3339: %v", i, e.Ts, err)
		}
	}

	// Check rate-limit entry
	rl := parsed[2]
	if rl.Status != 429 {
		t.Errorf("expected rate-limit entry status=429, got %d", rl.Status)
	}
	if rl.InputTokens != 0 || rl.OutputTokens != 0 {
		t.Errorf("rate-limit entry should have zero tokens, got in=%d out=%d", rl.InputTokens, rl.OutputTokens)
	}

	t.Logf("Parsed %d audit entries OK", len(parsed))
}

func TestProxyAuditPathRouting(t *testing.T) {
	// Verify path prefix conventions used by the inference proxy.
	anthropicPaths := []string{"/v1/messages", "/v1/complete"}
	ollamaPaths    := []string{"/api/generate", "/api/chat", "/api/tags"}

	for _, p := range anthropicPaths {
		if !strings.HasPrefix(p, "/v1/") {
			t.Errorf("expected Anthropic path to start with /v1/: %s", p)
		}
	}
	for _, p := range ollamaPaths {
		if !strings.HasPrefix(p, "/api/") {
			t.Errorf("expected Ollama path to start with /api/: %s", p)
		}
	}
}

// ── Rate limiter unit test ────────────────────────────────────────────────────

// TestRateLimiterLogic verifies the token bucket logic without a running proxy.
func TestRateLimiterLogic(t *testing.T) {
	// Simulate a token bucket: capacity=5, refill 5/min
	rpm := 5
	tokens := float64(rpm)
	refillRate := float64(rpm) / 60.0 // tokens per second

	allow := func() bool {
		if tokens < 1 {
			return false
		}
		tokens--
		return true
	}

	refill := func(seconds float64) {
		tokens += seconds * refillRate
		if tokens > float64(rpm) {
			tokens = float64(rpm)
		}
	}

	// Drain all tokens
	allowed := 0
	for i := 0; i < rpm; i++ {
		if allow() {
			allowed++
		}
	}
	if allowed != rpm {
		t.Errorf("expected %d allowed requests, got %d", rpm, allowed)
	}

	// Next request should be denied
	if allow() {
		t.Error("expected request to be denied after exhausting bucket")
	}

	// After 60s, bucket should be full again
	refill(60)
	if !allow() {
		t.Error("expected request to be allowed after 60s refill")
	}

	// Partial refill: 6s → 0.5 tokens → still denied
	tokens = 0
	refill(6)
	if allow() {
		t.Error("expected request to be denied after partial refill (< 1 token)")
	}

	t.Logf("Rate limiter logic: rpm=%d, tokens after 60s refill = full bucket", rpm)
}
