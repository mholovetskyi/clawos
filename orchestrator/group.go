package main

import (
	"time"
)

// AgentGroup represents a named set of agent VMs that can collaborate.
type AgentGroup struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Leader    string            `json:"leader"`
	Members   []GroupMember     `json:"members,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
}

// GroupMember is a single agent inside a group.
type GroupMember struct {
	AgentName  string `json:"agent_name"`
	Role       string `json:"role"`       // "leader" | "worker" | "observer"
	GatewayURL string `json:"gateway_url"` // http://10.0.0.X:18789
}
