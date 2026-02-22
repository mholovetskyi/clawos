package main

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// IdentityStore persists users and agent identity records.
type IdentityStore struct {
	db *sql.DB
}

func openStore(path string) (*IdentityStore, error) {
	db, err := sql.Open("sqlite", path+"?_journal=WAL&_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &IdentityStore{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *IdentityStore) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users (
    id         TEXT PRIMARY KEY,
    username   TEXT NOT NULL UNIQUE,
    role       TEXT NOT NULL DEFAULT 'viewer',
    provider   TEXT NOT NULL DEFAULT 'local',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_identities (
    agent_name   TEXT PRIMARY KEY,
    public_key   TEXT NOT NULL,          -- base64 Ed25519 public key
    key_file     TEXT NOT NULL,          -- path to encrypted .key file
    issued_at    TEXT NOT NULL,
    expires_at   TEXT NOT NULL
);
`)
	return err
}

// ── Users ─────────────────────────────────────────────────────────────────────

type UserRecord struct {
	ID        string
	Username  string
	Role      Role
	Provider  string
	CreatedAt time.Time
}

func (s *IdentityStore) UpsertUser(u UserRecord) error {
	_, err := s.db.Exec(`
INSERT INTO users(id, username, role, provider, created_at)
VALUES(?, ?, ?, ?, ?)
ON CONFLICT(username) DO UPDATE SET role=excluded.role`,
		u.ID, u.Username, string(u.Role), u.Provider, u.CreatedAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *IdentityStore) GetUser(username string) (*UserRecord, error) {
	row := s.db.QueryRow(`SELECT id, username, role, provider, created_at FROM users WHERE username=?`, username)
	var u UserRecord
	var createdAt string
	if err := row.Scan(&u.ID, &u.Username, (*string)(&u.Role), &u.Provider, &createdAt); err != nil {
		return nil, err
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	return &u, nil
}

func (s *IdentityStore) ListUsers() ([]UserRecord, error) {
	rows, err := s.db.Query(`SELECT id, username, role, provider, created_at FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserRecord
	for rows.Next() {
		var u UserRecord
		var createdAt string
		if err := rows.Scan(&u.ID, &u.Username, (*string)(&u.Role), &u.Provider, &createdAt); err != nil {
			return nil, err
		}
		u.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

// ── Agent Identities ──────────────────────────────────────────────────────────

type AgentIdentityRecord struct {
	AgentName string
	PublicKey string
	KeyFile   string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

func (s *IdentityStore) SaveAgentIdentity(r AgentIdentityRecord) error {
	_, err := s.db.Exec(`
INSERT OR REPLACE INTO agent_identities(agent_name, public_key, key_file, issued_at, expires_at)
VALUES(?, ?, ?, ?, ?)`,
		r.AgentName, r.PublicKey, r.KeyFile,
		r.IssuedAt.UTC().Format(time.RFC3339),
		r.ExpiresAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *IdentityStore) GetAgentIdentity(agentName string) (*AgentIdentityRecord, error) {
	row := s.db.QueryRow(`SELECT agent_name, public_key, key_file, issued_at, expires_at FROM agent_identities WHERE agent_name=?`, agentName)
	var r AgentIdentityRecord
	var issuedAt, expiresAt string
	if err := row.Scan(&r.AgentName, &r.PublicKey, &r.KeyFile, &issuedAt, &expiresAt); err != nil {
		return nil, err
	}
	r.IssuedAt, _ = time.Parse(time.RFC3339, issuedAt)
	r.ExpiresAt, _ = time.Parse(time.RFC3339, expiresAt)
	return &r, nil
}

func (s *IdentityStore) Close() error { return s.db.Close() }
