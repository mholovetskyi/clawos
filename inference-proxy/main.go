// ClawOS inference proxy — Phase 3.
//
// Sits on the VM bridge (10.0.0.1:11435) between agent VMs and LLM backends.
// Routes /api/* → Ollama (local), /v1/* → Anthropic API (cloud).
// Enforces per-agent rate limits and tracks token usage in SQLite.
//
// Environment variables:
//
//	CLAWOS_PROXY_ADDR           — listen address (default: 10.0.0.1:11435)
//	CLAWOS_OLLAMA_URL           — Ollama backend URL (default: http://127.0.0.1:11434)
//	CLAWOS_ANTHROPIC_URL        — Anthropic API base URL (default: https://api.anthropic.com)
//	CLAWOS_PROXY_DB             — SQLite DB path (default: /var/lib/clawos/proxy.db)
//	CLAWOS_PROXY_RATE_LIMIT_RPM — per-agent RPM limit (default: 60)
//	CLAWOS_OUTPUT_DIR           — audit log directory (default: /var/log/clawos/ebpf)
package main

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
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

	store, err := openUsageStore(cfg.DBPath)
	if err != nil {
		slog.Error("usage store init failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	proxy, err := newProxy(cfg, store)
	if err != nil {
		slog.Error("proxy init failed", "err", err)
		os.Exit(1)
	}
	defer proxy.auditLog.Close()

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// ── Health ────────────────────────────────────────────────────────────────
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// ── Metrics: all agents ────────────────────────────────────────────────────
	r.Get("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		records, err := store.List()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if records == nil {
			records = []UsageRecord{}
		}
		json.NewEncoder(w).Encode(records)
	})

	// ── Metrics: single agent ─────────────────────────────────────────────────
	r.Get("/metrics/{agent}", func(w http.ResponseWriter, r *http.Request) {
		agent := chi.URLParam(r, "agent")
		records, err := store.GetAgent(agent)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if records == nil {
			records = []UsageRecord{}
		}
		json.NewEncoder(w).Encode(records)
	})

	// ── LLM proxy: Ollama (/api/*) + Anthropic (/v1/*) ───────────────────────
	r.Handle("/api/*", proxy)
	r.Handle("/v1/*", proxy)

	srv := &http.Server{Addr: cfg.ListenAddr, Handler: r}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("inference-proxy starting",
		"addr", cfg.ListenAddr,
		"ollama_url", cfg.OllamaURL,
		"anthropic_url", cfg.AnthropicAPIURL,
		"db", cfg.DBPath,
		"rate_limit_rpm", cfg.RateLimitRPM,
		"audit_log_dir", cfg.AuditLogDir,
	)

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down inference-proxy...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

// openAppendFile opens a file for appending, creating it if needed.
func openAppendFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0640)
}
