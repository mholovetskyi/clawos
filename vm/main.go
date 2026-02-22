package main

import (
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	// Configure structured JSON logging — output goes to stderr so systemd
	// can capture it with journald. All downstream log.Printf calls are
	// bridged through the slog default handler.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))
	log.SetFlags(0) // disable timestamp prefix — slog adds its own

	cfg, err := loadDaemonConfig()
	if err != nil {
		slog.Error("config error", "err", err)
		os.Exit(1)
	}

	store := NewVMStore(cfg.VMStateDir)
	store.LoadFromDisk()

	launcher := NewLauncher(cfg, store)
	router := newRouter(launcher, store)

	addr := fmt.Sprintf(":%d", cfg.ListenPort)
	slog.Info("vm-launcher starting",
		"addr", addr,
		"state_dir", cfg.VMStateDir,
		"workspace_base", cfg.WorkspaceBase,
		"bridge", cfg.BridgeName,
		"bridge_ip", cfg.BridgeIP,
		"kernel", cfg.KernelPath,
		"rootfs", cfg.RootfsPath,
		"inference_proxy", cfg.InferenceProxyURL,
		"signing_enabled", cfg.SigningPubKeyHex != "" || cfg.SigningPubKeyFile != "",
	)

	if err := http.ListenAndServe(addr, router); err != nil {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}

func newRouter(l *Launcher, s *VMStore) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Get("/health", handleHealth)
	r.Post("/vms", handleLaunchVM(l))
	r.Get("/vms", handleListVMs(s))
	r.Get("/vms/{name}", handleGetVM(s))
	r.Delete("/vms/{name}", handleStopVM(l))

	return r
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handleLaunchVM(l *Launcher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req LaunchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		if req.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}

		rec, err := l.Launch(req)
		if err != nil {
			slog.Error("VM launch failed", "agent", req.Name, "err", err)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		slog.Info("VM launched", "agent", rec.Name, "id", rec.ID, "ip", rec.GatewayIP)
		writeJSON(w, http.StatusCreated, rec)
	}
}

func handleListVMs(s *VMStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.List())
	}
}

func handleGetVM(s *VMStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		rec, ok := s.GetByName(name)
		if !ok {
			rec2, ok2 := s.Get(name)
			if !ok2 {
				writeError(w, http.StatusNotFound, "VM "+name+" not found")
				return
			}
			rec = rec2
		}
		writeJSON(w, http.StatusOK, rec)
	}
}

func handleStopVM(l *Launcher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "name")
		if err := l.Stop(name); err != nil {
			slog.Error("VM stop failed", "agent", name, "err", err)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		slog.Info("VM stopped", "agent", name)
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
