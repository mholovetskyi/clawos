package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// auditAPI reads eBPF syscall JSONL logs and serves them via REST + SSE.
type auditAPI struct {
	logDir string
	bus    *EventBus
}

func newAuditAPI(logDir string, bus *EventBus) *auditAPI {
	return &auditAPI{logDir: logDir, bus: bus}
}

// Query handles GET /api/audit — returns filtered log lines as a JSON array.
// Query params: agent=<name>, since=<RFC3339>, limit=<n> (default 100)
func (a *auditAPI) Query(w http.ResponseWriter, r *http.Request) {
	agentFilter := r.URL.Query().Get("agent")
	sinceStr := r.URL.Query().Get("since")
	limitStr := r.URL.Query().Get("limit")

	limit := 100
	if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
		limit = n
	}

	var sinceTime time.Time
	if sinceStr != "" {
		sinceTime, _ = time.Parse(time.RFC3339, sinceStr)
	}

	logFile := filepath.Join(a.logDir, "syscalls.jsonl")
	f, err := os.Open(logFile)
	if err != nil {
		if os.IsNotExist(err) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]interface{}{})
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	var events []json.RawMessage
	scanner := bufio.NewScanner(f)
	for scanner.Scan() && len(events) < limit {
		line := scanner.Bytes()
		var ev map[string]interface{}
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if agentFilter != "" {
			agentID, _ := ev["agent_id"].(string)
			if agentID != agentFilter {
				continue
			}
		}
		if !sinceTime.IsZero() {
			tsStr, _ := ev["timestamp"].(string)
			ts, err := time.Parse(time.RFC3339, tsStr)
			if err != nil || ts.Before(sinceTime) {
				continue
			}
		}
		events = append(events, json.RawMessage(append([]byte{}, line...)))
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(events)
}

// StreamSSE handles GET /events/audit — streams new JSONL lines via SSE.
// It polls for new lines every 500ms.
func (a *auditAPI) StreamSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	logFile := filepath.Join(a.logDir, "syscalls.jsonl")

	// Start reading from end of file
	f, err := os.Open(logFile)
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var offset int64
	if err == nil {
		offset, _ = f.Seek(0, 2) // seek to end
		f.Close()
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		case <-ticker.C:
			f, err := os.Open(logFile)
			if err != nil {
				continue
			}
			f.Seek(offset, 0)
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				line := scanner.Text()
				fmt.Fprintf(w, "data: %s\n\n", line)
			}
			offset, _ = f.Seek(0, 1)
			f.Close()
			flusher.Flush()
		}
	}
}
