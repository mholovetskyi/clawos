// web-search skill: reads a JSON query from stdin, calls DuckDuckGo Instant
// Answer API, writes a JSON result to stdout.
//
// Input:  {"query": "golang programming"}
// Output: {"query": "...", "abstract": "...", "results": [...]}
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

type Request struct {
	Query string `json:"query"`
}

type Result struct {
	Query    string        `json:"query"`
	Abstract string        `json:"abstract"`
	Source   string        `json:"source,omitempty"`
	Results  []TopicResult `json:"results,omitempty"`
	Error    string        `json:"error,omitempty"`
}

type TopicResult struct {
	Text    string `json:"text"`
	FirstURL string `json:"first_url"`
}

func main() {
	// Read request from stdin
	var req Request
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		writeError("decode input: " + err.Error())
		os.Exit(1)
	}
	if req.Query == "" {
		writeError("query is required")
		os.Exit(1)
	}

	result, err := search(req.Query)
	if err != nil {
		writeError(err.Error())
		os.Exit(1)
	}

	json.NewEncoder(os.Stdout).Encode(result)
}

func search(query string) (*Result, error) {
	endpoint := "https://api.duckduckgo.com/"
	params := url.Values{
		"q":      {query},
		"format": {"json"},
		"no_html": {"1"},
		"skip_disambig": {"1"},
	}

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(endpoint + "?" + params.Encode())
	if err != nil {
		return nil, fmt.Errorf("HTTP request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	// DDG response
	var ddg struct {
		Abstract       string `json:"Abstract"`
		AbstractSource string `json:"AbstractSource"`
		RelatedTopics  []struct {
			Text     string `json:"Text"`
			FirstURL string `json:"FirstURL"`
		} `json:"RelatedTopics"`
	}
	if err := json.Unmarshal(body, &ddg); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	result := &Result{
		Query:    query,
		Abstract: ddg.Abstract,
		Source:   ddg.AbstractSource,
	}
	for _, rt := range ddg.RelatedTopics {
		if rt.Text != "" {
			result.Results = append(result.Results, TopicResult{
				Text:     rt.Text,
				FirstURL: rt.FirstURL,
			})
		}
		if len(result.Results) >= 5 {
			break
		}
	}
	return result, nil
}

func writeError(msg string) {
	json.NewEncoder(os.Stderr).Encode(Result{Error: msg})
}
