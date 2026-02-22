package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// RouteRequest is the body accepted by POST /route.
type RouteRequest struct {
	From    string          `json:"from"`
	To      string          `json:"to"`
	Payload json.RawMessage `json:"payload"`
}

// RouteResponse wraps the target agent's response body.
type RouteResponse struct {
	From    string          `json:"from"`
	To      string          `json:"to"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// Router resolves target gateway URLs and proxies inter-agent messages.
type Router struct {
	store  *Store
	client *http.Client
}

func newRouter(store *Store) *Router {
	return &Router{store: store, client: &http.Client{}}
}

// Route delivers a message from one agent to another.
// It looks up the target's gateway URL from the group_members table,
// then POSTs the raw payload to http://{gateway}/agent/message.
func (r *Router) Route(req RouteRequest, msgID string) (RouteResponse, error) {
	gwURL, err := r.store.GetMemberGateway(req.To)
	if err != nil {
		return RouteResponse{}, fmt.Errorf("unknown agent %q: %w", req.To, err)
	}

	// Record for audit before attempting delivery.
	_ = r.store.RecordMessage(msgID, req.From, req.To, req.Payload)

	target := gwURL + "/agent/message"
	resp, err := r.client.Post(target, "application/json", bytes.NewReader(req.Payload))
	if err != nil {
		return RouteResponse{}, fmt.Errorf("delivery to %s: %w", target, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return RouteResponse{
			From:  req.From,
			To:    req.To,
			Error: fmt.Sprintf("agent returned %d: %s", resp.StatusCode, body),
		}, nil
	}

	return RouteResponse{
		From:    req.From,
		To:      req.To,
		Payload: json.RawMessage(body),
	}, nil
}
