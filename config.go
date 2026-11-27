package oracle

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// FromEnv builds an Oracle and handler settings from environment variables.
// It returns ErrNotConfigured when ORACLE_MODEL is empty so a host program
// can treat Oracle as an optional feature.
//
//	ORACLE_PROVIDER        openai (default) or anthropic
//	ORACLE_BASE_URL        API base URL, provider default when empty
//	ORACLE_API_KEY         API key, optional for local servers
//	ORACLE_MODEL           model name, required
//	ORACLE_TOKEN_PARAM     openai only: max_tokens (default) or max_completion_tokens
//	ORACLE_TEMPERATURE     sampling temperature, default 0.8, negative omits it
//	ORACLE_AUTH_TOKEN      when set, clients must send Authorization: Bearer <token>
//	ORACLE_ALLOW_ORIGIN    comma separated CORS origins, or *
//	ORACLE_RATE_PER_MIN    requests per minute per client, default 20
//	ORACLE_MAX_CONCURRENT  simultaneous model calls, default 8
//	ORACLE_TRUST_PROXY     1 to read the client address from X-Forwarded-For
func FromEnv() (*Oracle, HandlerConfig, error) {
	model := strings.TrimSpace(os.Getenv("ORACLE_MODEL"))
	if model == "" {
		return nil, HandlerConfig{}, ErrNotConfigured
	}
	base := os.Getenv("ORACLE_BASE_URL")
	key := os.Getenv("ORACLE_API_KEY")

	var p Provider
	switch kind := strings.ToLower(envDefault("ORACLE_PROVIDER", "openai")); kind {
	case "openai":
		p = &OpenAI{BaseURL: base, APIKey: key, Model: model, TokenParam: os.Getenv("ORACLE_TOKEN_PARAM")}
	case "anthropic":
		if key == "" {
			return nil, HandlerConfig{}, fmt.Errorf("oracle: ORACLE_API_KEY is required for the anthropic provider")
		}
		p = &Anthropic{BaseURL: base, APIKey: key, Model: model}
	default:
		return nil, HandlerConfig{}, fmt.Errorf("oracle: unknown ORACLE_PROVIDER %q, use openai or anthropic", kind)
	}

	temp := 0.8
	if v := os.Getenv("ORACLE_TEMPERATURE"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, HandlerConfig{}, fmt.Errorf("oracle: bad ORACLE_TEMPERATURE: %w", err)
		}
		temp = f
	}
	rate, err := envInt("ORACLE_RATE_PER_MIN", 20)
	if err != nil {
		return nil, HandlerConfig{}, err
	}
	conc, err := envInt("ORACLE_MAX_CONCURRENT", 8)
	if err != nil {
		return nil, HandlerConfig{}, err
	}
	var origins []string
	for _, o := range strings.Split(os.Getenv("ORACLE_ALLOW_ORIGIN"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	cfg := HandlerConfig{
		AuthToken:      os.Getenv("ORACLE_AUTH_TOKEN"),
		AllowOrigins:   origins,
		RatePerMinute:  rate,
		MaxConcurrent:  conc,
		TrustProxy:     os.Getenv("ORACLE_TRUST_PROXY") == "1",
		RequestTimeout: 120 * time.Second,
	}
	return New(p, WithTemperature(temp)), cfg, nil
}

func envDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("oracle: bad %s %q", key, v)
	}
	return n, nil
}
