package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// VMStore is a thread-safe registry of VMRecords, backed by JSON files on disk.
type VMStore struct {
	mu       sync.RWMutex
	records  map[string]*VMRecord // keyed by VM ID
	byName   map[string]string    // name → ID index
	stateDir string
}

// NewVMStore creates a VMStore backed by stateDir.
func NewVMStore(stateDir string) *VMStore {
	return &VMStore{
		records:  make(map[string]*VMRecord),
		byName:   make(map[string]string),
		stateDir: stateDir,
	}
}

// LoadFromDisk restores VM state from JSON files in stateDir.
// Called at daemon startup to recover state across restarts.
func (s *VMStore) LoadFromDisk() {
	entries, err := os.ReadDir(s.stateDir)
	if err != nil {
		log.Printf("store: could not read state dir %s: %v", s.stateDir, err)
		return
	}
	loaded := 0
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(s.stateDir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("store: skipping %s: %v", path, err)
			continue
		}
		var rec VMRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			log.Printf("store: skipping malformed %s: %v", path, err)
			continue
		}
		s.records[rec.ID] = &rec
		s.byName[rec.Name] = rec.ID
		loaded++
	}
	log.Printf("store: loaded %d VM records from disk", loaded)
}

// Save inserts or updates a VMRecord in memory and persists it to disk.
func (s *VMStore) Save(rec *VMRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.records[rec.ID] = rec
	s.byName[rec.Name] = rec.ID

	return s.persist(rec)
}

// Get retrieves a VMRecord by ID.
func (s *VMStore) Get(id string) (*VMRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[id]
	return rec, ok
}

// GetByName retrieves a VMRecord by agent name.
func (s *VMStore) GetByName(name string) (*VMRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byName[name]
	if !ok {
		return nil, false
	}
	rec, ok := s.records[id]
	return rec, ok
}

// List returns all VMRecords (copy).
func (s *VMStore) List() []*VMRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*VMRecord, 0, len(s.records))
	for _, rec := range s.records {
		out = append(out, rec)
	}
	return out
}

// Delete removes a VMRecord from memory and disk.
func (s *VMStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.records[id]; ok {
		delete(s.byName, rec.Name)
		delete(s.records, id)
	}
	path := filepath.Join(s.stateDir, id+".json")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("store: failed to delete %s: %v", path, err)
	}
}

func (s *VMStore) persist(rec *VMRecord) error {
	if err := os.MkdirAll(s.stateDir, 0750); err != nil {
		return fmt.Errorf("store: create state dir: %w", err)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("store: marshal record: %w", err)
	}
	path := filepath.Join(s.stateDir, rec.ID+".json")
	return os.WriteFile(path, data, 0640)
}

// WritePIDFile writes all currently-running VM PIDs to path, one entry per line:
//
//	<pid> <agent-name>
//
// monitor-daemon reads this file to correlate eBPF kernel events (which carry
// the Firecracker host PID) with the corresponding agent VM name and ID.
// The file is overwritten atomically on every VM start and stop.
func (s *VMStore) WritePIDFile(path string) error {
	s.mu.RLock()
	var lines []string
	for _, rec := range s.records {
		if rec.Status == VMStatusRunning && rec.PID > 0 {
			lines = append(lines, fmt.Sprintf("%d %s", rec.PID, rec.Name))
		}
	}
	s.mu.RUnlock()

	sort.Strings(lines) // deterministic output for diffing / debugging

	content := strings.Join(lines, "\n")
	if len(lines) > 0 {
		content += "\n"
	}

	// Ensure the directory exists (/run/clawos is a tmpfs on NixOS hosts)
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return fmt.Errorf("store: WritePIDFile mkdir: %w", err)
	}

	// Write atomically via a temp file + rename
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0640); err != nil {
		return fmt.Errorf("store: WritePIDFile write: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: WritePIDFile rename: %w", err)
	}
	return nil
}
