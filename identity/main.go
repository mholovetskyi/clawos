package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	// Structured JSON logging — captured by journald / log aggregators.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))
	log.SetFlags(0) // disable timestamp prefix — slog adds its own

	cfg := loadConfig()

	// Load (or generate) the Ed25519 signing key.
	signingKey, err := loadOrCreateSigningKey(cfg.SigningKeyPath)
	if err != nil {
		log.Fatalf("signing key: %v", err)
	}

	// Load (or generate and persist) the AES-256-GCM master key.
	// Never uses an ephemeral key — that would silently invalidate all
	// encrypted agent keys stored in the database on every restart.
	masterKey, err := loadOrCreateMasterKey(cfg.MasterKey, cfg.MasterKeyPath)
	if err != nil {
		log.Fatalf("master key: %v", err)
	}

	store, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer store.Close()

	agentIDMgr := newAgentIdentityManager(store, signingKey, masterKey, "/var/lib/clawos/identities")

	// Convert Ed25519 private key to []byte for JWT signing.
	signingKeyBytes := []byte(signingKey)
	pubKeyBytes := signingKey.Public().(ed25519.PublicKey)

	samlHandler, err := newSAMLHandler(cfg, store, signingKeyBytes)
	if err != nil {
		log.Printf("SAML disabled: %v", err)
	}
	oidcHandler, err := newOIDCHandler(cfg, store, signingKeyBytes)
	if err != nil {
		log.Printf("OIDC disabled: %v", err)
	}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// ── Health ────────────────────────────────────────────────────────────────
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// ── Public signing key (used by controlplane to validate JWTs) ────────────
	r.Get("/public-key", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"algorithm":  "EdDSA",
			"public_key": base64.StdEncoding.EncodeToString(pubKeyBytes),
		})
	})

	// ── SAML ──────────────────────────────────────────────────────────────────
	if samlHandler != nil {
		r.Get("/saml/metadata", samlHandler.MetadataHandler)
		r.Post("/saml/acs", samlHandler.ACSHandler)
	} else {
		r.Get("/saml/metadata", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "SAML not configured", http.StatusNotImplemented)
		})
	}

	// ── OIDC ──────────────────────────────────────────────────────────────────
	if oidcHandler != nil {
		r.Post("/oidc/token", oidcHandler.TokenExchange)
	} else {
		r.Post("/oidc/token", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "OIDC not configured", http.StatusNotImplemented)
		})
	}

	// ── Agent Identities ──────────────────────────────────────────────────────
	// Called by vm-launcher after VM boot to obtain a JWT for the agent.
	r.Post("/agents/{name}/identity", func(w http.ResponseWriter, r *http.Request) {
		agentName := chi.URLParam(r, "name")
		var req struct {
			Capabilities []string `json:"capabilities"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Capabilities == nil {
			req.Capabilities = []string{"execute", "observe"}
		}
		token, pubKey, err := agentIDMgr.IssueIdentity(agentName, req.Capabilities)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{
			"token":      token,
			"public_key": pubKey,
			"agent":      agentName,
		})
	})

	r.Get("/agents/{name}/identity", func(w http.ResponseWriter, r *http.Request) {
		pubKey, err := agentIDMgr.GetPublicKey(chi.URLParam(r, "name"))
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"public_key": pubKey})
	})

	// ── User management (admin-only) ──────────────────────────────────────────
	r.Get("/users", func(w http.ResponseWriter, r *http.Request) {
		users, err := store.ListUsers()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(users)
	})

	// ── Server lifecycle ──────────────────────────────────────────────────────
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: r}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("identity manager HTTP listening on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down identity manager...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

// loadOrCreateMasterKey returns the AES-256-GCM master key used to encrypt
// per-agent Ed25519 private keys stored in the database.
//
// Priority (first non-empty source wins):
//  1. hexVal — the CLAWOS_MASTER_KEY environment variable (64 hex chars)
//  2. keyPath file — read the hex key from disk
//  3. Generate a new 32-byte random key, persist it to keyPath (chmod 0600)
//
// The process fatals rather than generating an ephemeral in-memory key: using
// an ephemeral key would silently invalidate all stored encrypted agent keys
// every time the identity manager restarts.
func loadOrCreateMasterKey(hexVal, keyPath string) ([]byte, error) {
	// Priority 1: explicit env var
	if hexVal != "" {
		log.Printf("identity: master key loaded from CLAWOS_MASTER_KEY env var")
		return decodeMasterKeyHex(hexVal)
	}

	// Priority 2: key file
	if data, err := os.ReadFile(keyPath); err == nil {
		trimmed := strings.TrimSpace(string(data))
		log.Printf("identity: master key loaded from %s", keyPath)
		return decodeMasterKeyHex(trimmed)
	}

	// Priority 3: generate a new key and persist it
	log.Printf("identity: master key not found — generating new key at %s", keyPath)
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	hexKey := hex.EncodeToString(key)

	if err := os.MkdirAll(filepath.Dir(keyPath), 0750); err != nil {
		return nil, fmt.Errorf("create master key directory %s: %w", filepath.Dir(keyPath), err)
	}
	if err := os.WriteFile(keyPath, []byte(hexKey+"\n"), 0600); err != nil {
		return nil, fmt.Errorf("persist master key to %s: %w", keyPath, err)
	}
	log.Printf("identity: master key generated and persisted to %s (chmod 0600)", keyPath)
	return key, nil
}

// decodeMasterKeyHex decodes a 64-character hex string into 32 raw bytes.
func decodeMasterKeyHex(hexStr string) ([]byte, error) {
	if len(hexStr) != 64 {
		return nil, fmt.Errorf("master key must be 64 hex chars (32 bytes), got %d chars", len(hexStr))
	}
	key, err := hex.DecodeString(hexStr)
	if err != nil {
		return nil, fmt.Errorf("decode master key hex: %w", err)
	}
	return key, nil
}
