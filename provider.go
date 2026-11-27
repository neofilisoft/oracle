package oracle

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"
)

// Message is one chat message sent to a model.
type Message struct {
	Role    string
	Content string
}

// Request is what Oracle asks a model to do.
type Request struct {
	System      string
	Messages    []Message
	MaxTokens   int
	Temperature float64 // a negative value omits the parameter
}

// StreamResult describes how a model stream ended.
type StreamResult struct {
	Truncated bool
}

// Provider streams a completion from a language model. Implementations call
// onDelta for every text fragment, in order. If onDelta returns an error the
// provider must stop and return it.
//
// Oracle ships OpenAI and Anthropic implementations. OpenAI speaks the chat
// completions protocol that OpenAI, Ollama, llama.cpp, vLLM, LM Studio,
// OpenRouter and many other servers share, so it covers local and hosted
// models alike.
type Provider interface {
	Name() string
	Stream(ctx context.Context, req Request, onDelta func(string) error) (StreamResult, error)
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			MaxIdleConns:          16,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

func trimBase(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

// Collect runs a stream to completion and returns the sanitized text.
func Collect(ctx context.Context, p Provider, req Request) (string, StreamResult, error) {
	var sb strings.Builder
	res, err := p.Stream(ctx, req, func(d string) error {
		sb.WriteString(Sanitize(d))
		return nil
	})
	return sb.String(), res, err
}
