package oracle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// Anthropic talks to the Messages API. Oracle keeps its own identity; this
// only chooses which model does the thinking.
type Anthropic struct {
	BaseURL string // default https://api.anthropic.com
	APIKey  string
	Model   string
	Client  *http.Client
}

func (p *Anthropic) Name() string { return "anthropic:" + p.Model }

func (p *Anthropic) Stream(ctx context.Context, req Request, onDelta func(string) error) (StreamResult, error) {
	base := trimBase(p.BaseURL)
	if base == "" {
		base = "https://api.anthropic.com"
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
	}
	body := map[string]any{"model": p.Model, "max_tokens": maxTokens, "messages": msgs, "stream": true}
	if req.System != "" {
		body["system"] = req.System
	}
	if req.Temperature >= 0 {
		body["temperature"] = req.Temperature
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return StreamResult{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return StreamResult{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	hreq.Header.Set("anthropic-version", "2023-06-01")
	hreq.Header.Set("x-api-key", p.APIKey)
	client := p.Client
	if client == nil {
		client = defaultClient
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return StreamResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return StreamResult{}, upstreamError(resp)
	}
	return parseAnthropicStream(resp.Body, onDelta)
}

// parseAnthropicStream reads a Messages API event stream.
func parseAnthropicStream(r io.Reader, onDelta func(string) error) (StreamResult, error) {
	var res StreamResult
	err := ReadSSE(r, func(ev Event) error {
		switch ev.Name {
		case "content_block_delta":
			var d struct {
				Delta struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(ev.Data), &d); err != nil {
				return fmt.Errorf("oracle: bad stream chunk: %w", err)
			}
			if d.Delta.Type == "text_delta" && d.Delta.Text != "" {
				return onDelta(d.Delta.Text)
			}
		case "message_delta":
			var d struct {
				Delta struct {
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(ev.Data), &d); err != nil {
				return fmt.Errorf("oracle: bad stream chunk: %w", err)
			}
			if d.Delta.StopReason == "max_tokens" {
				res.Truncated = true
			}
		case "message_stop":
			return errStopStream
		case "error":
			var e struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal([]byte(ev.Data), &e)
			return &ProviderError{Message: e.Error.Message}
		}
		return nil
	})
	return res, err
}
