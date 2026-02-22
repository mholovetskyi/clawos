package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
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

// listenVsock accepts connections on the vsock host socket (CID 2, given port).
// Each connection carries framed JSON route requests: 4-byte LE length + body.
func listenVsock(port uint32, router *Router) {
	// AF_VSOCK = 40 on Linux; VMADDR_CID_HOST = 2
	const AF_VSOCK = 40
	const VMADDR_CID_HOST = 2

	fd, err := syscall.Socket(AF_VSOCK, syscall.SOCK_STREAM, 0)
	if err != nil {
		log.Printf("vsock socket: %v (vsock may not be available)", err)
		return
	}
	defer syscall.Close(fd)

	// sockaddr_vm: {family=AF_VSOCK, reserved1=0, port=port, cid=VMADDR_CID_HOST}
	sa := &syscall.RawSockaddrAny{}
	// Manually encode sockaddr_vm as raw bytes.
	// Layout: uint16 family, uint16 reserved1, uint32 port, uint32 cid, [4]uint8 zero_padding
	type sockaddrVM struct {
		Family    uint16
		Reserved1 uint16
		Port      uint32
		CID       uint32
		_         [4]uint8
	}
	_ = sa // We use the raw syscall approach below via net.FileListener trick

	// Bind using raw syscall
	addr := make([]byte, 16)
	binary.LittleEndian.PutUint16(addr[0:2], AF_VSOCK)
	binary.LittleEndian.PutUint16(addr[2:4], 0)
	binary.LittleEndian.PutUint32(addr[4:8], port)
	binary.LittleEndian.PutUint32(addr[8:12], VMADDR_CID_HOST)

	if err := syscall.Bind(fd, &syscall.RawSockaddrAny{
		Addr: *(*[112]int8)(addr),
	}); err != nil {
		log.Printf("vsock bind: %v", err)
		return
	}
	if err := syscall.Listen(fd, 16); err != nil {
		log.Printf("vsock listen: %v", err)
		return
	}

	f := os.NewFile(uintptr(fd), "vsock")
	ln, err := net.FileListener(f)
	if err != nil {
		log.Printf("vsock FileListener: %v", err)
		return
	}
	defer ln.Close()
	log.Printf("vsock listening on CID 2 port %d", port)

	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("vsock accept: %v", err)
			return
		}
		go handleVsockConn(conn, router)
	}
}

func handleVsockConn(conn net.Conn, router *Router) {
	defer conn.Close()
	for {
		var length uint32
		if err := binary.Read(conn, binary.LittleEndian, &length); err != nil {
			if err != io.EOF {
				log.Printf("vsock read length: %v", err)
			}
			return
		}
		buf := make([]byte, length)
		if _, err := io.ReadFull(conn, buf); err != nil {
			log.Printf("vsock read body: %v", err)
			return
		}
		var req RouteRequest
		if err := json.Unmarshal(buf, &req); err != nil {
			log.Printf("vsock parse: %v", err)
			continue
		}
		resp, err := router.Route(req, agentID())
		if err != nil {
			log.Printf("vsock route error: %v", err)
		}
		out, _ := json.Marshal(resp)
		_ = binary.Write(conn, binary.LittleEndian, uint32(len(out)))
		_, _ = conn.Write(out)
	}
}
