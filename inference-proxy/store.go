package main

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// UsageRecord summarises token consumption for one agent.
type UsageRecord struct {
	Agent        string    `json:"agent"`
	Model        string    `json:"model"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	Requests     int64     `json:"requests"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// UsageStore persists per-agent LLM token usage in SQLite.
type UsageStore struct {
	db *sql.DB
}

func openUsageStore(path string) (*UsageStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS usage (
		agent         TEXT NOT NULL,
		model         TEXT NOT NULL,
		input_tokens  INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		requests      INTEGER NOT NULL DEFAULT 0,
		updated_at    TEXT NOT NULL,
		PRIMARY KEY (agent, model)
	)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create table: %w", err)
	}
	return &UsageStore{db: db}, nil
}

func (s *UsageStore) Close() error { return s.db.Close() }

// Add accumulates token usage for a given agent + model pair.
func (s *UsageStore) Add(agent, model string, inputTokens, outputTokens int64) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		INSERT INTO usage (agent, model, input_tokens, output_tokens, requests, updated_at)
		VALUES (?, ?, ?, ?, 1, ?)
		ON CONFLICT(agent, model) DO UPDATE SET
			input_tokens  = input_tokens  + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			requests      = requests      + 1,
			updated_at    = excluded.updated_at
	`, agent, model, inputTokens, outputTokens, now)
	return err
}

// List returns all usage records, ordered by agent name.
func (s *UsageStore) List() ([]UsageRecord, error) {
	rows, err := s.db.Query(`
		SELECT agent, model, input_tokens, output_tokens, requests, updated_at
		FROM usage ORDER BY agent, model
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []UsageRecord
	for rows.Next() {
		var r UsageRecord
		var updatedAt string
		if err := rows.Scan(&r.Agent, &r.Model, &r.InputTokens, &r.OutputTokens, &r.Requests, &updatedAt); err != nil {
			return nil, err
		}
		r.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
		records = append(records, r)
	}
	return records, rows.Err()
}

// GetAgent returns usage records for a single agent.
func (s *UsageStore) GetAgent(agent string) ([]UsageRecord, error) {
	rows, err := s.db.Query(`
		SELECT agent, model, input_tokens, output_tokens, requests, updated_at
		FROM usage WHERE agent = ? ORDER BY model
	`, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []UsageRecord
	for rows.Next() {
		var r UsageRecord
		var updatedAt string
		if err := rows.Scan(&r.Agent, &r.Model, &r.InputTokens, &r.OutputTokens, &r.Requests, &updatedAt); err != nil {
			return nil, err
		}
		r.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
		records = append(records, r)
	}
	return records, rows.Err()
}
