// Package ai provides an optional local inference client (Ollama). The MVP
// works without it; every AI-backed result must fall back to a deterministic
// path and must record its model identity.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is a minimal Ollama JSON-generation client.
type Client struct {
	baseURL string
	model   string
	http    *http.Client
}

// New returns nil when baseURL is empty, which disables AI features.
func New(baseURL, model string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil
	}
	if model == "" {
		model = "qwen2.5:7b"
	}
	return &Client{
		baseURL: baseURL,
		model:   model,
		http:    &http.Client{Timeout: 25 * time.Second},
	}
}

// Model returns the configured model name.
func (c *Client) Model() string {
	if c == nil {
		return ""
	}
	return c.model
}

// GenerateJSON asks the model for a single JSON object and decodes it. Ollama
// runs locally, so prompts never leave the machine. Callers must validate the
// semantic content and fall back on failure.
func (c *Client) GenerateJSON(ctx context.Context, prompt string, out any) error {
	if c == nil {
		return fmt.Errorf("ai disabled")
	}
	body, _ := json.Marshal(map[string]any{
		"model":  c.model,
		"prompt": prompt,
		"stream": false,
		"format": "json",
		"options": map[string]any{
			"temperature": 0.1,
			"num_predict": 512,
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var envelope struct {
		Response string `json:"response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("decode ollama envelope: %w", err)
	}
	if err := json.Unmarshal([]byte(envelope.Response), out); err != nil {
		return fmt.Errorf("decode ollama json result: %w", err)
	}
	return nil
}
