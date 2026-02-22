package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
)

// SkillManifest is the parsed content of a skill's manifest.json.
type SkillManifest struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Metadata   SkillMetadata   `json:"metadata"`
	Spec       SkillSpec       `json:"spec"`
}

type SkillMetadata struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type SkillSpec struct {
	Capabilities SkillCapabilities `json:"capabilities"`
	Sandbox      SkillSandbox      `json:"sandbox"`
}

type SkillCapabilities struct {
	Network    SkillNetworkCaps    `json:"network,omitempty"`
	Filesystem SkillFilesystemCaps `json:"filesystem,omitempty"`
}

type SkillNetworkCaps struct {
	Outbound []string `json:"outbound,omitempty"`
}

type SkillFilesystemCaps struct {
	Read  []string `json:"read,omitempty"`
	Write []string `json:"write,omitempty"`
}

type SkillSandbox struct {
	AppArmor string `json:"apparmor,omitempty"`
	Seccomp  string `json:"seccomp,omitempty"`
}

// skillsAPI reads skill manifests from the registry directory.
type skillsAPI struct {
	registryDir string
}

func newSkillsAPI(registryDir string) *skillsAPI {
	return &skillsAPI{registryDir: registryDir}
}

// List reads all manifest.json files under registryDir and returns them.
func (a *skillsAPI) List(w http.ResponseWriter, _ *http.Request) {
	entries, err := os.ReadDir(a.registryDir)
	if err != nil {
		if os.IsNotExist(err) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]SkillManifest{})
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var skills []SkillManifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		manifestPath := filepath.Join(a.registryDir, e.Name(), "manifest.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			continue
		}
		var m SkillManifest
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		skills = append(skills, m)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(skills)
}

// Get returns a single skill manifest by ID.
func (a *skillsAPI) Get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	manifestPath := filepath.Join(a.registryDir, id, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}
