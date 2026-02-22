package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// agentID generates a short unique ID using time + pid.
func agentID() string {
	return fmt.Sprintf("%d%d", time.Now().UnixNano(), os.Getpid())
}

func main() {
	cfg := loadConfig()

	store, err := openStore(cfg.DBPath)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer store.Close()

	router := newRouter(store)
	engine := newWorkflowEngine(store)

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// ── Health ────────────────────────────────────────────────────────────────
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// ── Groups ────────────────────────────────────────────────────────────────
	r.Post("/groups", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name   string            `json:"name"`
			Leader string            `json:"leader"`
			Labels map[string]string `json:"labels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		g := &AgentGroup{
			ID:        agentID(),
			Name:      req.Name,
			Leader:    req.Leader,
			Labels:    req.Labels,
			CreatedAt: time.Now().UTC(),
		}
		if err := store.CreateGroup(g); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(g)
	})

	r.Get("/groups", func(w http.ResponseWriter, _ *http.Request) {
		groups, err := store.ListGroups()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for _, g := range groups {
			members, _ := store.ListMembers(g.ID)
			g.Members = members
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(groups)
	})

	r.Get("/groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		g, err := store.GetGroup(chi.URLParam(r, "id"))
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		g.Members, _ = store.ListMembers(g.ID)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(g)
	})

	r.Delete("/groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.DeleteGroup(chi.URLParam(r, "id")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// ── Members ───────────────────────────────────────────────────────────────
	r.Post("/groups/{id}/members", func(w http.ResponseWriter, r *http.Request) {
		var m GroupMember
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		groupID := chi.URLParam(r, "id")
		if err := store.AddMember(groupID, m); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(m)
	})

	r.Delete("/groups/{id}/members/{agent}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.RemoveMember(chi.URLParam(r, "id"), chi.URLParam(r, "agent")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// ── Message Routing ───────────────────────────────────────────────────────
	r.Post("/route", func(w http.ResponseWriter, r *http.Request) {
		var req RouteRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp, err := router.Route(req, agentID())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	})

	// ── Workflows ─────────────────────────────────────────────────────────────
	r.Post("/workflows", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			GroupID string         `json:"group_id"`
			Kind    WorkflowKind   `json:"kind"`
			Steps   []WorkflowStep `json:"steps"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wf := &Workflow{
			ID:      agentID(),
			GroupID: req.GroupID,
			Kind:    req.Kind,
			Steps:   req.Steps,
		}
		if err := engine.Start(wf); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(wf)
	})

	r.Get("/workflows/{id}", func(w http.ResponseWriter, r *http.Request) {
		wf, err := store.GetWorkflow(chi.URLParam(r, "id"))
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(wf)
	})

	// ── Start servers ─────────────────────────────────────────────────────────
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: r}

	// Vsock listener in background
	go listenVsock(cfg.VsockPort, router)

	// Graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("orchestrator HTTP listening on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down orchestrator...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

