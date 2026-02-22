package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed ui/*.html
var uiFS embed.FS

func main() {
	cfg := loadConfig()
	bus := newEventBus()

	agents := newAgentsAPI(cfg.LauncherURL, bus)
	skills := newSkillsAPI(cfg.SkillRegistryDir)
	audit := newAuditAPI(cfg.EBPFLogDir, bus)
	identity := newIdentityAPI(cfg.IdentityURL)

	// Start background poller: sync agent status → SSE every 2s
	go pollAgentStatus(cfg.LauncherURL, bus)

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// ── Static UI files ───────────────────────────────────────────────────────
	// Serve HTMX locally (downloaded via Nix, avoids CDN dep in air-gapped env).
	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.Dir("/var/lib/clawos/static"))))

	// Serve embedded HTML
	uiSub, _ := fs.Sub(uiFS, "ui")
	r.Handle("/ui/*", http.StripPrefix("/ui/", http.FileServer(http.FS(uiSub))))

	// Dashboard root
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		data, _ := uiFS.ReadFile("ui/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})

	// ── Health ────────────────────────────────────────────────────────────────
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// ── REST API ──────────────────────────────────────────────────────────────
	r.Route("/api", func(r chi.Router) {
		// Agents
		r.Get("/agents", agents.List)
		r.Post("/agents", agents.Spawn)
		r.Get("/agents/{name}", agents.Get)
		r.Delete("/agents/{name}", agents.Stop)

		// Skills
		r.Get("/skills", skills.List)
		r.Get("/skills/{id}", skills.Get)

		// Audit
		r.Get("/audit", audit.Query)

		// Identity proxy
		r.Get("/identity/public-key", identity.ProxyPublicKey)
		r.Get("/identity/agents/{name}", identity.ProxyAgentIdentity)
		r.Get("/identity/users", identity.ProxyUsers)
	})

	// ── SSE Streams ───────────────────────────────────────────────────────────
	r.Get("/events/agents", func(w http.ResponseWriter, r *http.Request) {
		bus.ServeSSE("agents", w, r)
	})
	r.Get("/events/audit", audit.StreamSSE)

	// ── Server lifecycle ──────────────────────────────────────────────────────
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: r}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("control plane listening on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down control plane...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

// pollAgentStatus polls vm-launcher every 2s and publishes agent status updates to the bus.
func pollAgentStatus(launcherURL string, bus *EventBus) {
	type vmRecord struct {
		Name      string `json:"name"`
		Status    string `json:"status"`
		GatewayIP string `json:"gateway_ip"`
		Model     string `json:"model"`
	}

	prev := map[string]vmRecord{}
	client := &http.Client{Timeout: 3 * time.Second}

	for range time.Tick(2 * time.Second) {
		resp, err := client.Get(launcherURL + "/vms")
		if err != nil {
			continue
		}
		var vms []vmRecord
		if err := json.NewDecoder(resp.Body).Decode(&vms); err != nil {
			resp.Body.Close()
			continue
		}
		resp.Body.Close()

		curr := map[string]vmRecord{}
		for _, v := range vms {
			curr[v.Name] = v
			old, ok := prev[v.Name]
			if !ok || old.Status != v.Status {
				bus.Publish("agents", map[string]interface{}{
					"event": "status",
					"vm":    v,
				})
			}
		}
		// Detect stopped VMs
		for name := range prev {
			if _, ok := curr[name]; !ok {
				bus.Publish("agents", map[string]interface{}{
					"event": "stopped",
					"name":  name,
				})
			}
		}
		prev = curr
	}
}

// pathValue is a compatibility shim for r.PathValue (Go 1.22+).
// chi URLParam is used in handlers; this is for the plain net/http handlers in api_skills/api_identity.
func pathValue(r *http.Request, key string) string {
	return fmt.Sprintf("%v", r.PathValue(key))
}
