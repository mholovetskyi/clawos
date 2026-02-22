package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// agentsAPI proxies agent CRUD to vm-launcher and publishes SSE events.
type agentsAPI struct {
	launcherURL string
	bus         *EventBus
	client      *http.Client
}

func newAgentsAPI(launcherURL string, bus *EventBus) *agentsAPI {
	return &agentsAPI{launcherURL: launcherURL, bus: bus, client: &http.Client{}}
}

// List returns all running VMs from vm-launcher.
func (a *agentsAPI) List(w http.ResponseWriter, _ *http.Request) {
	resp, err := a.client.Get(a.launcherURL + "/vms")
	if err != nil {
		http.Error(w, "launcher unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// Spawn forwards a spawn request to vm-launcher and publishes an SSE event.
func (a *agentsAPI) Spawn(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp, err := a.client.Post(a.launcherURL+"/vms", "application/json", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "launcher unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusCreated {
		var rec map[string]interface{}
		_ = json.Unmarshal(respBody, &rec)
		a.bus.Publish("agents", map[string]interface{}{"event": "spawned", "vm": rec})
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(respBody)
}

// Stop sends a DELETE to vm-launcher and publishes an SSE event.
func (a *agentsAPI) Stop(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	req, _ := http.NewRequest(http.MethodDelete, a.launcherURL+"/vms/"+name, nil)
	resp, err := a.client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		a.bus.Publish("agents", map[string]string{"event": "stopped", "name": name})
	}

	w.WriteHeader(resp.StatusCode)
}

// Get returns details for a single VM.
func (a *agentsAPI) Get(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	resp, err := a.client.Get(fmt.Sprintf("%s/vms/%s", a.launcherURL, name))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
