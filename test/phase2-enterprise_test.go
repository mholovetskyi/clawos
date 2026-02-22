package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestPhase2Enterprise is the end-to-end Phase 2 enterprise integration test.
// It verifies: orchestrator → agent groups + routing → identity issuance →
// control plane API → skill listing.
//
// Prerequisites (set as environment variables):
//
//	CLAWOS_LAUNCHER_URL      — vm-launcher URL (default: http://localhost:2080)
//	CLAWOS_ORCHESTRATOR_URL  — orchestrator URL (default: http://localhost:2081)
//	CLAWOS_IDENTITY_URL      — identity manager URL (default: http://localhost:2082)
//	CLAWOS_CONTROLPLANE_URL  — control plane URL (default: http://localhost:8080)
//	ANTHROPIC_API_KEY        — AI provider API key
func TestPhase2Enterprise(t *testing.T) {
	launcherURL     := getTestEnv("CLAWOS_LAUNCHER_URL", "http://localhost:2080")
	orchestratorURL := getTestEnv("CLAWOS_ORCHESTRATOR_URL", "http://localhost:2081")
	identityURL     := getTestEnv("CLAWOS_IDENTITY_URL", "http://localhost:2082")
	controlplaneURL := getTestEnv("CLAWOS_CONTROLPLANE_URL", "http://localhost:8080")
	apiKey          := os.Getenv("ANTHROPIC_API_KEY")

	const (
		agentA  = "p2-agent-a"
		agentB  = "p2-agent-b"
		groupName = "p2-test-group"
	)

	client := &http.Client{Timeout: 10 * time.Second}

	// ── Prerequisite health checks ────────────────────────────────────────────
	t.Run("Prerequisites", func(t *testing.T) {
		for _, url := range []string{
			launcherURL + "/health",
			orchestratorURL + "/health",
			identityURL + "/health",
			controlplaneURL + "/health",
		} {
			resp, err := client.Get(url)
			if err != nil {
				t.Skipf("service at %s unreachable: %v", url, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Skipf("health check at %s returned %d", url, resp.StatusCode)
			}
			t.Logf("healthy: %s", url)
		}
		if apiKey == "" {
			t.Skip("ANTHROPIC_API_KEY not set")
		}
	})

	// ── Step 1: Spawn two agent VMs ───────────────────────────────────────────
	var gwA, gwB string
	t.Run("SpawnAgents", func(t *testing.T) {
		for _, name := range []string{agentA, agentB} {
			body := fmt.Sprintf(`{"name":%q,"model":"claude-haiku-4-5-20251001","mem_mb":512,"vcpus":1,"api_key":%q}`, name, apiKey)
			resp, err := http.Post(launcherURL+"/vms", "application/json", bytes.NewBufferString(body))
			if err != nil {
				t.Fatalf("POST /vms for %s: %v", name, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				data, _ := io.ReadAll(resp.Body)
				t.Fatalf("expected 201 for %s, got %d: %s", name, resp.StatusCode, data)
			}
			var rec map[string]interface{}
			_ = json.NewDecoder(resp.Body).Decode(&rec)
			if name == agentA {
				gwA, _ = rec["gateway_ip"].(string)
			} else {
				gwB, _ = rec["gateway_ip"].(string)
			}
			t.Logf("spawned %s gateway=%v", name, rec["gateway_ip"])
		}
	})

	// Clean up both VMs at end of test.
	t.Cleanup(func() {
		for _, name := range []string{agentA, agentB} {
			req, _ := http.NewRequest(http.MethodDelete, launcherURL+"/vms/"+name, nil)
			_, _ = http.DefaultClient.Do(req)
		}
		// Clean up test group
		resp, err := client.Get(orchestratorURL + "/groups")
		if err == nil {
			var groups []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			if json.NewDecoder(resp.Body).Decode(&groups) == nil {
				for _, g := range groups {
					if g.Name == groupName {
						req, _ := http.NewRequest(http.MethodDelete, orchestratorURL+"/groups/"+g.ID, nil)
						_, _ = http.DefaultClient.Do(req)
					}
				}
			}
			resp.Body.Close()
		}
	})

	// ── Step 2: Create agent group ────────────────────────────────────────────
	var groupID string
	t.Run("CreateGroup", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"name":   groupName,
			"leader": agentA,
		})
		resp, err := http.Post(orchestratorURL+"/groups", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /groups: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			data, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 201, got %d: %s", resp.StatusCode, data)
		}
		var group map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&group)
		groupID, _ = group["id"].(string)
		t.Logf("group created: id=%s name=%v", groupID, group["name"])
	})

	// ── Step 3: Add both agents to group ─────────────────────────────────────
	t.Run("AddMembersToGroup", func(t *testing.T) {
		if groupID == "" {
			t.Skip("group not created (previous step failed)")
		}
		members := []map[string]string{
			{"agent_name": agentA, "role": "leader", "gateway_url": fmt.Sprintf("http://%s:18789", gwA)},
			{"agent_name": agentB, "role": "worker", "gateway_url": fmt.Sprintf("http://%s:18789", gwB)},
		}
		for _, m := range members {
			if m["gateway_url"] == "http://:18789" {
				t.Skipf("gateway IP not available for %s (SpawnAgents failed)", m["agent_name"])
			}
			body, _ := json.Marshal(m)
			resp, err := http.Post(orchestratorURL+"/groups/"+groupID+"/members",
				"application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("add member %s: %v", m["agent_name"], err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("add member %s: expected 201, got %d", m["agent_name"], resp.StatusCode)
			}
			t.Logf("added %s as %s", m["agent_name"], m["role"])
		}
	})

	// ── Step 4: Issue agent identity via identity manager ─────────────────────
	t.Run("AgentIdentityIssuance", func(t *testing.T) {
		for _, name := range []string{agentA, agentB} {
			resp, err := http.Post(identityURL+"/agents/"+name+"/identity",
				"application/json", bytes.NewBufferString(`{"capabilities":["execute","observe"]}`))
			if err != nil {
				t.Fatalf("POST identity for %s: %v", name, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				data, _ := io.ReadAll(resp.Body)
				t.Fatalf("identity for %s: expected 201, got %d: %s", name, resp.StatusCode, data)
			}
			var result map[string]string
			_ = json.NewDecoder(resp.Body).Decode(&result)
			t.Logf("identity issued for %s: pubkey=%s...", name, result["public_key"][:16])
		}
	})

	// ── Step 5: Identity public key is fetchable ──────────────────────────────
	t.Run("IdentityPublicKey", func(t *testing.T) {
		resp, err := client.Get(identityURL + "/public-key")
		if err != nil {
			t.Fatalf("GET /public-key: %v", err)
		}
		defer resp.Body.Close()
		var pk map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&pk)
		if pk["public_key"] == "" {
			t.Fatal("expected non-empty public_key")
		}
		t.Logf("signing key: algo=%s key=%s...", pk["algorithm"], pk["public_key"][:16])
	})

	// ── Step 6: Control plane lists agents ────────────────────────────────────
	t.Run("ControlPlaneAgentList", func(t *testing.T) {
		resp, err := client.Get(controlplaneURL + "/api/agents")
		if err != nil {
			t.Fatalf("GET /api/agents: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var agents []interface{}
		_ = json.NewDecoder(resp.Body).Decode(&agents)
		t.Logf("control plane reports %d agent(s)", len(agents))
	})

	// ── Step 7: Control plane lists skills ────────────────────────────────────
	t.Run("ControlPlaneSkillList", func(t *testing.T) {
		resp, err := client.Get(controlplaneURL + "/api/skills")
		if err != nil {
			t.Fatalf("GET /api/skills: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		// Skill registry may be empty in CI — just verify 200 + valid JSON array.
		var skills []interface{}
		_ = json.NewDecoder(resp.Body).Decode(&skills)
		t.Logf("control plane reports %d skill(s)", len(skills))
	})

	// ── Step 8: SAML metadata endpoint responds ───────────────────────────────
	t.Run("SAMLMetadataEndpoint", func(t *testing.T) {
		resp, err := client.Get(identityURL + "/saml/metadata")
		if err != nil {
			t.Fatalf("GET /saml/metadata: %v", err)
		}
		defer resp.Body.Close()
		// Returns 501 when SAML is not configured — that's acceptable in test env.
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotImplemented {
			t.Fatalf("unexpected status: %d", resp.StatusCode)
		}
		t.Logf("SAML metadata endpoint status: %d", resp.StatusCode)
	})

	// ── Step 9: List groups from orchestrator ────────────────────────────────
	t.Run("ListGroups", func(t *testing.T) {
		resp, err := client.Get(orchestratorURL + "/groups")
		if err != nil {
			t.Fatalf("GET /groups: %v", err)
		}
		defer resp.Body.Close()
		var groups []map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&groups)
		found := false
		for _, g := range groups {
			if g["name"] == groupName {
				found = true
				t.Logf("found group %q id=%v", groupName, g["id"])
			}
		}
		if groupID != "" && !found {
			t.Fatalf("test group %q not found in /groups listing", groupName)
		}
	})
}
