package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// LauncherClient is an HTTP client for the vm-launcher daemon.
type LauncherClient struct {
	BaseURL    string
	httpClient *http.Client
}

// NewLauncherClient creates a client pointed at the given base URL.
func NewLauncherClient(baseURL string) *LauncherClient {
	return &LauncherClient{
		BaseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 120 * time.Second, // VM launch can take up to 30s
		},
	}
}

// VMStatus mirrors the server's VMStatus type.
type VMStatus string

// VMRecord mirrors the server's VMRecord type.
type VMRecord struct {
	Name         string    `json:"name"`
	ID           string    `json:"id"`
	Model        string    `json:"model"`
	SocketPath   string    `json:"socket_path"`
	PID          int       `json:"pid"`
	GatewayIP    string    `json:"gateway_ip"`
	TapDevice    string    `json:"tap_device"`
	WorkspaceDir string    `json:"workspace_dir"`
	Status       VMStatus  `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	StoppedAt    time.Time `json:"stopped_at,omitempty"`
	ErrorMsg     string    `json:"error,omitempty"`
}

// LaunchRequest mirrors the server's LaunchRequest type.
type LaunchRequest struct {
	Name      string `json:"name"`
	Model     string `json:"model"`
	MemMB     int    `json:"mem_mb"`
	VCPUs     int    `json:"vcpus"`
	APIKey    string `json:"api_key"`
	GroupName string `json:"group_name,omitempty"` // Phase 2: assign to orchestrator group
}

// Health checks if the vm-launcher is reachable.
func (c *LauncherClient) Health() error {
	resp, err := c.httpClient.Get(c.BaseURL + "/health")
	if err != nil {
		return fmt.Errorf("vm-launcher unreachable at %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vm-launcher health check returned %d", resp.StatusCode)
	}
	return nil
}

// SpawnAgent launches a new agent VM.
func (c *LauncherClient) SpawnAgent(req LaunchRequest) (*VMRecord, error) {
	body, _ := json.Marshal(req)
	resp, err := c.httpClient.Post(c.BaseURL+"/vms", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("POST /vms: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		var errResp map[string]string
		_ = json.Unmarshal(respBody, &errResp)
		return nil, fmt.Errorf("launch failed (%d): %s", resp.StatusCode, errResp["error"])
	}

	var rec VMRecord
	if err := json.Unmarshal(respBody, &rec); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return &rec, nil
}

// StopAgent stops a VM by name.
func (c *LauncherClient) StopAgent(name string) error {
	req, _ := http.NewRequest(http.MethodDelete, c.BaseURL+"/vms/"+name, nil)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("DELETE /vms/%s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		var errResp map[string]string
		_ = json.Unmarshal(body, &errResp)
		return fmt.Errorf("stop failed (%d): %s", resp.StatusCode, errResp["error"])
	}
	return nil
}

// ListAgents returns all VMRecords.
func (c *LauncherClient) ListAgents() ([]*VMRecord, error) {
	resp, err := c.httpClient.Get(c.BaseURL + "/vms")
	if err != nil {
		return nil, fmt.Errorf("GET /vms: %w", err)
	}
	defer resp.Body.Close()

	var records []*VMRecord
	if err := json.NewDecoder(resp.Body).Decode(&records); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return records, nil
}

// GetAgent returns a single VMRecord by name or ID.
func (c *LauncherClient) GetAgent(name string) (*VMRecord, error) {
	resp, err := c.httpClient.Get(c.BaseURL + "/vms/" + name)
	if err != nil {
		return nil, fmt.Errorf("GET /vms/%s: %w", name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("agent %q not found", name)
	}

	var rec VMRecord
	if err := json.NewDecoder(resp.Body).Decode(&rec); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return &rec, nil
}
