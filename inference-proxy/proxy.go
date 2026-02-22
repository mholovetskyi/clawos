package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// RateLimiter implements a per-agent token-bucket rate limiter.
// Tokens refill at RPM/60 per second (one token = one request).
type RateLimiter struct {
	mu     sync.Mutex
	rpm    int
	agents map[string]*agentBucket
}

type agentBucket struct {
	tokens   float64
	lastFill time.Time
}

func newRateLimiter(rpm int) *RateLimiter {
	return &RateLimiter{rpm: rpm, agents: make(map[string]*agentBucket)}
}

// Allow returns true if the agent may make a request (and consumes one token).
func (rl *RateLimiter) Allow(agent string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, ok := rl.agents[agent]
	if !ok {
		b = &agentBucket{tokens: float64(rl.rpm), lastFill: time.Now()}
		rl.agents[agent] = b
	}

	// Refill tokens based on elapsed time
	now := time.Now()
	elapsed := now.Sub(b.lastFill).Seconds()
	refill := elapsed * float64(rl.rpm) / 60.0
	b.tokens += refill
	if b.tokens > float64(rl.rpm) {
		b.tokens = float64(rl.rpm)
	}
	b.lastFill = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Proxy routes LLM API requests from agent VMs to the appropriate backend.
//
//   - Paths starting with /api/  → Ollama
//   - Paths starting with /v1/   → Anthropic API
//
// The agent identity is read from the X-Clawos-Agent request header.
// Token usage is recorded after successful responses.
type Proxy struct {
	cfg         *Config
	store       *UsageStore
	limiter     *RateLimiter
	ollamaProxy *httputil.ReverseProxy
	anthropicRP *httputil.ReverseProxy
	auditLog    *AuditLogger
}

func newProxy(cfg *Config, store *UsageStore) (*Proxy, error) {
	ollamaURL, err := url.Parse(cfg.OllamaURL)
	if err != nil {
		return nil, err
	}
	anthropicURL, err := url.Parse(cfg.AnthropicAPIURL)
	if err != nil {
		return nil, err
	}

	ollamaRP := httputil.NewSingleHostReverseProxy(ollamaURL)
	anthropicRP := httputil.NewSingleHostReverseProxy(anthropicURL)

	// Override Host header for Anthropic (required by their API)
	origDirector := anthropicRP.Director
	anthropicRP.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = anthropicURL.Host
	}

	auditLog, err := newAuditLogger(cfg.AuditLogDir)
	if err != nil {
		return nil, err
	}

	return &Proxy{
		cfg:         cfg,
		store:       store,
		limiter:     newRateLimiter(cfg.RateLimitRPM),
		ollamaProxy: ollamaRP,
		anthropicRP: anthropicRP,
		auditLog:    auditLog,
	}, nil
}

// ServeHTTP implements http.Handler — performs rate limiting, then proxies.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	agent := r.Header.Get("X-Clawos-Agent")
	if agent == "" {
		agent = "unknown"
	}

	// Rate limit
	if !p.limiter.Allow(agent) {
		http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
		p.auditLog.Log(agent, r.Method, r.URL.Path, http.StatusTooManyRequests, 0, 0)
		return
	}

	// Route by path prefix, intercept response to track token usage
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/"):
		// Ollama path — intercept response to record usage
		p.proxyWithUsage(w, r, p.ollamaProxy, agent, "ollama")
	case strings.HasPrefix(r.URL.Path, "/v1/"):
		// Anthropic path
		p.proxyWithUsage(w, r, p.anthropicRP, agent, "anthropic")
	default:
		http.Error(w, `{"error":"unknown path"}`, http.StatusNotFound)
	}
}

// proxyWithUsage proxies the request and extracts token usage from the response body.
func (p *Proxy) proxyWithUsage(w http.ResponseWriter, r *http.Request, rp *httputil.ReverseProxy, agent, backend string) {
	// Buffer the response in a private recorder (NOT sharing w.Header() — that
	// would expose the live header map to the reverse proxy before we're ready
	// to write and would cause a data race if the proxy writes headers concurrently).
	rec := &responseRecorder{header: make(http.Header), buf: &bytes.Buffer{}}
	rp.ServeHTTP(rec, r)

	// Copy buffered upstream headers to the real response writer.
	// Do this BEFORE calling w.WriteHeader so they are included in the response.
	for k, v := range rec.header {
		w.Header()[k] = v
	}

	// Default to 200 if the upstream never called WriteHeader
	// (e.g. a proxy error with no explicit status).
	if rec.status == 0 {
		rec.status = http.StatusOK
	}

	// Parse token usage from the buffered response
	inputTokens, outputTokens, model := extractUsage(rec.buf.Bytes(), backend)

	// Write actual response to client
	w.WriteHeader(rec.status)
	_, _ = w.Write(rec.buf.Bytes())

	// Record usage asynchronously
	if inputTokens > 0 || outputTokens > 0 {
		go func() {
			if err := p.store.Add(agent, model, inputTokens, outputTokens); err != nil {
				log.Printf("proxy: usage store: %v", err)
			}
		}()
	}

	p.auditLog.Log(agent, r.Method, r.URL.Path, rec.status, inputTokens, outputTokens)
}

// extractUsage parses token usage from a JSON response body.
// Returns (inputTokens, outputTokens, modelName).
func extractUsage(body []byte, backend string) (int64, int64, string) {
	switch backend {
	case "anthropic":
		// Anthropic response: {"usage":{"input_tokens":N,"output_tokens":N},"model":"..."}
		var resp struct {
			Model string `json:"model"`
			Usage struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(body, &resp); err == nil {
			return resp.Usage.InputTokens, resp.Usage.OutputTokens, resp.Model
		}
	case "ollama":
		// Ollama response: {"model":"...","eval_count":N,"prompt_eval_count":N}
		var resp struct {
			Model            string `json:"model"`
			PromptEvalCount  int64  `json:"prompt_eval_count"`
			EvalCount        int64  `json:"eval_count"`
		}
		if err := json.Unmarshal(body, &resp); err == nil {
			return resp.PromptEvalCount, resp.EvalCount, resp.Model
		}
	}
	return 0, 0, "unknown"
}

// responseRecorder captures an HTTP response for post-processing.
type responseRecorder struct {
	header http.Header
	buf    *bytes.Buffer
	status int
}

func (r *responseRecorder) Header() http.Header { return r.header }

// WriteHeader records the status code. Only the first call takes effect,
// matching the behaviour of http.ResponseWriter (subsequent calls are no-ops).
func (r *responseRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.buf.Write(b)
}

// nopWriteCloser wraps an io.Writer and adds a no-op Close method,
// producing an io.WriteCloser that discards data (used for the null audit logger).
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// AuditLogger writes proxy events as JSONL to the shared audit log directory.
type AuditLogger struct {
	mu  sync.Mutex
	out io.WriteCloser
}

func newAuditLogger(dir string) (*AuditLogger, error) {
	if dir == "" {
		return &AuditLogger{out: nopWriteCloser{io.Discard}}, nil
	}
	// Append to proxy-audit.jsonl in the shared eBPF log directory
	f, err := openAppendFile(dir + "/proxy-audit.jsonl")
	if err != nil {
		// Non-fatal: log warning and discard
		log.Printf("proxy: cannot open audit log in %s: %v", dir, err)
		return &AuditLogger{out: nopWriteCloser{io.Discard}}, nil
	}
	return &AuditLogger{out: f}, nil
}

func (a *AuditLogger) Log(agent, method, path string, status int, inputTokens, outputTokens int64) {
	entry := map[string]interface{}{
		"agent":         agent,
		"method":        method,
		"path":          path,
		"status":        status,
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"ts":            time.Now().UTC().Format(time.RFC3339),
	}
	line, _ := json.Marshal(entry)
	a.mu.Lock()
	defer a.mu.Unlock()
	_, _ = a.out.Write(append(line, '\n'))
}

func (a *AuditLogger) Close() error { return a.out.Close() }
