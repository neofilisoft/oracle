package oracle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAI talks to any server that implements POST {BaseURL}/chat/completions
// with streaming, for example:
//
//	OpenAI       https://api.openai.com/v1
//	Ollama       http://localhost:11434/v1
//	llama.cpp    http://localhost:8080/v1
//	vLLM         http://localhost:8000/v1
//	LM Studio    http://localhost:1234/v1
//	OpenRouter   https://openrouter.ai/api/v1
type OpenAI struct {
	BaseURL string
	APIKey  string // optional, local servers usually need none
	Model   string
	// TokenParam names the output limit field. It defaults to "max_tokens";
	// some newer OpenAI models require "max_completion_tokens".
	TokenParam string
	Client     *http.Client
}

func (p *OpenAI) Name() string { return "openai-compatible:" + p.Model }

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *OpenAI) Stream(ctx context.Context, req Request, onDelta func(string) error) (StreamResult, error) {
	base := trimBase(p.BaseURL)
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	tokenParam := p.TokenParam
	if tokenParam == "" {
		tokenParam = "max_tokens"
	}
	msgs := make([]map[string]string, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
	}
	body := map[string]any{"model": p.Model, "messages": msgs, "stream": true}
	if req.MaxTokens > 0 {
		body[tokenParam] = req.MaxTokens
	}
	if req.Temperature >= 0 {
		body["temperature"] = req.Temperature
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return StreamResult{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return StreamResult{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	if p.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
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
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return parseOpenAIJSON(resp.Body, onDelta)
	}
	return parseOpenAIStream(resp.Body, onDelta)
}

var defaultClient = newHTTPClient()

func upstreamError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	msg := strings.TrimSpace(string(b))
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &env) == nil && env.Error.Message != "" {
		msg = env.Error.Message
	}
	return &ProviderError{Status: resp.StatusCode, Message: msg}
}

// parseOpenAIStream reads a chat completions event stream.
func parseOpenAIStream(r io.Reader, onDelta func(string) error) (StreamResult, error) {
	var res StreamResult
	err := ReadSSE(r, func(ev Event) error {
		if ev.Data == "[DONE]" {
			return errStopStream
		}
		var c chatChunk
		if err := json.Unmarshal([]byte(ev.Data), &c); err != nil {
			return fmt.Errorf("oracle: bad stream chunk: %w", err)
		}
		if c.Error != nil {
			return &ProviderError{Message: c.Error.Message}
		}
		for _, ch := range c.Choices {
			if ch.Delta.Content != "" {
				if err := onDelta(ch.Delta.Content); err != nil {
					return err
				}
			}
			if ch.FinishReason != nil && *ch.FinishReason == "length" {
				res.Truncated = true
			}
		}
		return nil
	})
	return res, err
}

// parseOpenAIJSON handles servers that ignore stream=true and answer with one
// JSON document.
func parseOpenAIJSON(r io.Reader, onDelta func(string) error) (StreamResult, error) {
	var c chatChunk
	if err := json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&c); err != nil {
		return StreamResult{}, fmt.Errorf("oracle: bad model response: %w", err)
	}
	if c.Error != nil {
		return StreamResult{}, &ProviderError{Message: c.Error.Message}
	}
	if len(c.Choices) == 0 {
		return StreamResult{}, errors.New("oracle: model returned no choices")
	}
	ch := c.Choices[0]
	res := StreamResult{Truncated: ch.FinishReason != nil && *ch.FinishReason == "length"}
	if ch.Message.Content != "" {
		return res, onDelta(ch.Message.Content)
	}
	return res, nil
}
