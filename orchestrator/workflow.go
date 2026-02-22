package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// WorkflowKind determines execution order.
type WorkflowKind string

const (
	WorkflowSequential WorkflowKind = "sequential"
	WorkflowParallel   WorkflowKind = "parallel"
	WorkflowFanOut     WorkflowKind = "fan-out"
)

// WorkflowStep is a single task assigned to one agent.
type WorkflowStep struct {
	AgentName string          `json:"agent_name"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output,omitempty"`
	Status    string          `json:"status"` // pending | running | done | failed
	Error     string          `json:"error,omitempty"`
}

// Workflow orchestrates a set of steps across multiple agent VMs.
type Workflow struct {
	ID      string         `json:"id"`
	GroupID string         `json:"group_id"`
	Kind    WorkflowKind   `json:"kind"`
	Steps   []WorkflowStep `json:"steps"`
	Status  string         `json:"status"` // pending | running | done | failed
}

// WorkflowEngine runs workflows asynchronously and persists state.
type WorkflowEngine struct {
	store  *Store
	client *http.Client
}

func newWorkflowEngine(store *Store) *WorkflowEngine {
	return &WorkflowEngine{store: store, client: &http.Client{}}
}

// Start persists the workflow and kicks off async execution.
func (e *WorkflowEngine) Start(w *Workflow) error {
	w.Status = "running"
	for i := range w.Steps {
		w.Steps[i].Status = "pending"
	}
	if err := e.store.CreateWorkflow(w); err != nil {
		return err
	}
	go e.run(w)
	return nil
}

func (e *WorkflowEngine) run(w *Workflow) {
	switch w.Kind {
	case WorkflowSequential:
		e.runSequential(w)
	case WorkflowParallel, WorkflowFanOut:
		e.runParallel(w)
	default:
		e.runSequential(w)
	}
}

func (e *WorkflowEngine) runSequential(w *Workflow) {
	for i := range w.Steps {
		step := &w.Steps[i]
		step.Status = "running"
		_ = e.store.UpdateWorkflow(w)

		out, err := e.dispatchStep(w.GroupID, step)
		if err != nil {
			step.Status = "failed"
			step.Error = err.Error()
			w.Status = "failed"
			_ = e.store.UpdateWorkflow(w)
			return
		}
		step.Output = out
		step.Status = "done"
		_ = e.store.UpdateWorkflow(w)
	}
	w.Status = "done"
	_ = e.store.UpdateWorkflow(w)
}

func (e *WorkflowEngine) runParallel(w *Workflow) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	failed := false

	for i := range w.Steps {
		wg.Add(1)
		go func(step *WorkflowStep) {
			defer wg.Done()
			step.Status = "running"

			out, err := e.dispatchStep(w.GroupID, step)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				step.Status = "failed"
				step.Error = err.Error()
				failed = true
			} else {
				step.Output = out
				step.Status = "done"
			}
			_ = e.store.UpdateWorkflow(w)
		}(&w.Steps[i])
	}

	wg.Wait()
	if failed {
		w.Status = "failed"
	} else {
		w.Status = "done"
	}
	_ = e.store.UpdateWorkflow(w)
}

// dispatchStep POSTs the step input to the agent's gateway.
func (e *WorkflowEngine) dispatchStep(groupID string, step *WorkflowStep) (json.RawMessage, error) {
	gwURL, err := e.store.GetMemberGateway(step.AgentName)
	if err != nil {
		return nil, fmt.Errorf("unknown agent %q: %w", step.AgentName, err)
	}

	resp, err := e.client.Post(gwURL+"/agent/task", "application/json", bytes.NewReader(step.Input))
	if err != nil {
		return nil, fmt.Errorf("dispatch to %s: %w", step.AgentName, err)
	}
	defer resp.Body.Close()

	var result json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("agent %s returned %d: %s", step.AgentName, resp.StatusCode, result)
	}
	return result, nil
}
