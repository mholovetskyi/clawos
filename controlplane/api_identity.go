package main

import (
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// identityAPI proxies requests to the identity manager.
type identityAPI struct {
	identityURL string
	client      *http.Client
}

func newIdentityAPI(identityURL string) *identityAPI {
	return &identityAPI{identityURL: identityURL, client: &http.Client{}}
}

// ProxyPublicKey proxies GET /api/identity/public-key → identity /public-key
func (a *identityAPI) ProxyPublicKey(w http.ResponseWriter, r *http.Request) {
	a.proxy(w, r, "/public-key")
}

// ProxyAgentIdentity proxies GET /api/identity/agents/{name} → identity /agents/{name}/identity
func (a *identityAPI) ProxyAgentIdentity(w http.ResponseWriter, r *http.Request) {
	// chi.URLParam is required here — r.PathValue (Go 1.22 stdlib mux) does not
	// work with chi's router which stores URL parameters in its own context key.
	name := chi.URLParam(r, "name")
	a.proxy(w, r, "/agents/"+name+"/identity")
}

// ProxyUsers proxies GET /api/identity/users → identity /users
func (a *identityAPI) ProxyUsers(w http.ResponseWriter, r *http.Request) {
	a.proxy(w, r, "/users")
}

func (a *identityAPI) proxy(w http.ResponseWriter, r *http.Request, path string) {
	resp, err := a.client.Get(a.identityURL + path)
	if err != nil {
		http.Error(w, "identity service unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
