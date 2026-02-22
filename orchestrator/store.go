package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database and provides CRUD for groups, members,
// workflows, and the message audit log.
type Store struct {
	db *sql.DB
}

func openStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_journal=WAL&_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS groups (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    leader      TEXT NOT NULL,
    labels_json TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS group_members (
    group_id    TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    agent_name  TEXT NOT NULL,
    role        TEXT NOT NULL,
    gateway_url TEXT NOT NULL,
    PRIMARY KEY (group_id, agent_name)
);

CREATE TABLE IF NOT EXISTS workflows (
    id          TEXT PRIMARY KEY,
    group_id    TEXT NOT NULL REFERENCES groups(id),
    kind        TEXT NOT NULL,
    steps_json  TEXT NOT NULL DEFAULT '[]',
    status      TEXT NOT NULL DEFAULT 'pending',
    updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
    id           TEXT PRIMARY KEY,
    from_agent   TEXT NOT NULL,
    to_agent     TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    sent_at      TEXT NOT NULL
);
`)
	return err
}

// ── Groups ────────────────────────────────────────────────────────────────────

func (s *Store) CreateGroup(g *AgentGroup) error {
	labels, _ := json.Marshal(g.Labels)
	_, err := s.db.Exec(
		`INSERT INTO groups(id, name, leader, labels_json, created_at) VALUES(?,?,?,?,?)`,
		g.ID, g.Name, g.Leader, string(labels), g.CreatedAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) GetGroup(id string) (*AgentGroup, error) {
	row := s.db.QueryRow(`SELECT id, name, leader, labels_json, created_at FROM groups WHERE id=?`, id)
	return scanGroup(row)
}

func (s *Store) GetGroupByName(name string) (*AgentGroup, error) {
	row := s.db.QueryRow(`SELECT id, name, leader, labels_json, created_at FROM groups WHERE name=?`, name)
	return scanGroup(row)
}

func (s *Store) ListGroups() ([]*AgentGroup, error) {
	rows, err := s.db.Query(`SELECT id, name, leader, labels_json, created_at FROM groups ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AgentGroup
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) DeleteGroup(id string) error {
	_, err := s.db.Exec(`DELETE FROM groups WHERE id=?`, id)
	return err
}

type scanner interface {
	Scan(...any) error
}

func scanGroup(r scanner) (*AgentGroup, error) {
	var g AgentGroup
	var labelsJSON, createdAt string
	if err := r.Scan(&g.ID, &g.Name, &g.Leader, &labelsJSON, &createdAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(labelsJSON), &g.Labels)
	g.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	return &g, nil
}

// ── Members ───────────────────────────────────────────────────────────────────

func (s *Store) AddMember(groupID string, m GroupMember) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO group_members(group_id, agent_name, role, gateway_url) VALUES(?,?,?,?)`,
		groupID, m.AgentName, m.Role, m.GatewayURL,
	)
	return err
}

func (s *Store) RemoveMember(groupID, agentName string) error {
	_, err := s.db.Exec(`DELETE FROM group_members WHERE group_id=? AND agent_name=?`, groupID, agentName)
	return err
}

func (s *Store) ListMembers(groupID string) ([]GroupMember, error) {
	rows, err := s.db.Query(`SELECT agent_name, role, gateway_url FROM group_members WHERE group_id=?`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GroupMember
	for rows.Next() {
		var m GroupMember
		if err := rows.Scan(&m.AgentName, &m.Role, &m.GatewayURL); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetMemberGateway(agentName string) (string, error) {
	var url string
	err := s.db.QueryRow(`SELECT gateway_url FROM group_members WHERE agent_name=? LIMIT 1`, agentName).Scan(&url)
	return url, err
}

// ── Workflows ─────────────────────────────────────────────────────────────────

func (s *Store) CreateWorkflow(w *Workflow) error {
	steps, _ := json.Marshal(w.Steps)
	_, err := s.db.Exec(
		`INSERT INTO workflows(id, group_id, kind, steps_json, status, updated_at) VALUES(?,?,?,?,?,?)`,
		w.ID, w.GroupID, w.Kind, string(steps), w.Status, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) GetWorkflow(id string) (*Workflow, error) {
	row := s.db.QueryRow(`SELECT id, group_id, kind, steps_json, status FROM workflows WHERE id=?`, id)
	var w Workflow
	var stepsJSON string
	if err := row.Scan(&w.ID, &w.GroupID, &w.Kind, &stepsJSON, &w.Status); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(stepsJSON), &w.Steps)
	return &w, nil
}

func (s *Store) UpdateWorkflow(w *Workflow) error {
	steps, _ := json.Marshal(w.Steps)
	_, err := s.db.Exec(
		`UPDATE workflows SET steps_json=?, status=?, updated_at=? WHERE id=?`,
		string(steps), w.Status, time.Now().UTC().Format(time.RFC3339), w.ID,
	)
	return err
}

// ── Messages ──────────────────────────────────────────────────────────────────

func (s *Store) RecordMessage(id, from, to string, payload []byte) error {
	_, err := s.db.Exec(
		`INSERT INTO messages(id, from_agent, to_agent, payload_json, sent_at) VALUES(?,?,?,?,?)`,
		id, from, to, string(payload), time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) Close() error {
	return s.db.Close()
}
