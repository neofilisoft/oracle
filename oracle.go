// Package oracle is an open source AI interpreter for tarot readings.
//
// It is independent of any website: give it a finished card draw and it
// returns a reading from whichever language model you plug in. Use it as a Go
// library, mount NewHandler inside your own server, or run cmd/oracle as a
// standalone service that any frontend or backend can call over HTTP.
package oracle

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
)

// Version of the Oracle engine and wire protocol.
const Version = "1.0.0"

// Result is the outcome of an interpretation call.
type Result struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
	// Safety is true when the crisis guard answered instead of the model.
	Safety bool `json:"safety"`
}

// Advice is a spread suggestion.
type Advice struct {
	SpreadID string `json:"spreadId"`
	Reason   string `json:"reason"`
}

// Oracle interprets readings with a Provider. It is safe for concurrent use.
type Oracle struct {
	provider        Provider
	interpretTokens int
	followUpTokens  int
	adviseTokens    int
	temperature     float64
	crisisGuard     bool
	log             *slog.Logger
}

// Option configures an Oracle.
type Option func(*Oracle)

// WithTokens sets the output limits for a full reading, a follow-up and a
// spread suggestion.
func WithTokens(interpret, followUp, advise int) Option {
	return func(o *Oracle) { o.interpretTokens, o.followUpTokens, o.adviseTokens = interpret, followUp, advise }
}

// WithTemperature sets the sampling temperature. A negative value omits it.
func WithTemperature(t float64) Option { return func(o *Oracle) { o.temperature = t } }

// WithCrisisGuard turns the keyword crisis guard on or off. It is on by default.
func WithCrisisGuard(on bool) Option { return func(o *Oracle) { o.crisisGuard = on } }

// WithLogger sets the logger used for provider failures.
func WithLogger(l *slog.Logger) Option { return func(o *Oracle) { o.log = l } }

// New creates an Oracle that asks p for completions.
func New(p Provider, opts ...Option) *Oracle {
	o := &Oracle{
		provider:        p,
		interpretTokens: 2500,
		followUpTokens:  1200,
		adviseTokens:    300,
		temperature:     0.8,
		crisisGuard:     true,
		log:             slog.Default(),
	}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

// ProviderName describes the configured model backend.
func (o *Oracle) ProviderName() string {
	if o.provider == nil {
		return ""
	}
	return o.provider.Name()
}

func (o *Oracle) stream(ctx context.Context, req Request, onDelta func(string) error) (Result, error) {
	if o.provider == nil {
		return Result{}, &Error{Code: CodeNotConfigured, Message: "no model provider configured", Status: 503}
	}
	var sb strings.Builder
	res, err := o.provider.Stream(ctx, req, func(d string) error {
		d = Sanitize(d)
		if d == "" {
			return nil
		}
		sb.WriteString(d)
		if onDelta != nil {
			return onDelta(d)
		}
		return nil
	})
	out := Result{Text: sb.String(), Truncated: res.Truncated}
	if err != nil {
		return out, o.wrap(ctx, err)
	}
	if strings.TrimSpace(out.Text) == "" {
		return out, &Error{Code: CodeProvider, Message: "the model returned an empty answer", Status: 502}
	}
	return out, nil
}

func (o *Oracle) wrap(ctx context.Context, err error) error {
	var oe *Error
	if errors.As(err, &oe) {
		return err
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &Error{Code: CodeTimeout, Message: "the model took too long to answer", Status: 504}
	case errors.Is(ctx.Err(), context.Canceled):
		return &Error{Code: CodeCancelled, Message: "request cancelled", Status: 499}
	}
	var pe *ProviderError
	if errors.As(err, &pe) {
		o.log.Warn("oracle provider error", "status", pe.Status, "msg", pe.Message)
		if pe.Status == 429 {
			return &Error{Code: CodeRateLimited, Message: "the model provider is rate limiting requests", Status: 429}
		}
		return &Error{Code: CodeProvider, Message: "the model provider returned an error", Status: 502}
	}
	o.log.Warn("oracle provider failure", "err", err)
	return &Error{Code: CodeProvider, Message: "could not reach the model provider", Status: 502}
}

// Interpret writes a full reading. onDelta may be nil.
func (o *Oracle) Interpret(ctx context.Context, r Reading, lang string, onDelta func(string) error) (Result, error) {
	r, err := r.Normalize()
	if err != nil {
		return Result{}, err
	}
	if lang, err = NormalizeLang(lang); err != nil {
		return Result{}, err
	}
	if o.crisisGuard && CrisisCheck(r.Question) {
		return Result{Text: CrisisReply(lang), Safety: true}, nil
	}
	return o.stream(ctx, Request{
		System:      persona(lang),
		Messages:    []Message{{Role: "user", Content: interpretPrompt(r, lang)}},
		MaxTokens:   o.interpretTokens,
		Temperature: o.temperature,
	}, onDelta)
}

// FollowUp answers a question about a reading that was already interpreted.
// history starts with the assistant's first reading and alternates from there.
func (o *Oracle) FollowUp(ctx context.Context, r Reading, history []Turn, message, lang string, onDelta func(string) error) (Result, error) {
	r, err := r.Normalize()
	if err != nil {
		return Result{}, err
	}
	if lang, err = NormalizeLang(lang); err != nil {
		return Result{}, err
	}
	history, err = NormalizeHistory(history)
	if err != nil {
		return Result{}, err
	}
	message = Clean(message, MaxQuestionRunes)
	if message == "" {
		return Result{}, invalid("message is required")
	}
	if o.crisisGuard && CrisisCheck(r.Question, message) {
		return Result{Text: CrisisReply(lang), Safety: true}, nil
	}
	msgs := make([]Message, 0, len(history)+2)
	msgs = append(msgs, Message{Role: "user", Content: interpretPrompt(r, lang)})
	for _, t := range history {
		msgs = append(msgs, Message{Role: t.Role, Content: t.Content})
	}
	msgs = append(msgs, Message{Role: "user", Content: followUpPrompt(message, lang)})
	return o.stream(ctx, Request{
		System:      persona(lang),
		Messages:    msgs,
		MaxTokens:   o.followUpTokens,
		Temperature: o.temperature,
	}, onDelta)
}

// Advise picks the best spread for a question from the options offered.
func (o *Oracle) Advise(ctx context.Context, question string, spreads []SpreadOption, lang string) (Advice, error) {
	question = Clean(question, MaxQuestionRunes)
	if question == "" {
		return Advice{}, invalid("question is required")
	}
	spreads, err := NormalizeSpreads(spreads)
	if err != nil {
		return Advice{}, err
	}
	if lang, err = NormalizeLang(lang); err != nil {
		return Advice{}, err
	}
	if o.crisisGuard && CrisisCheck(question) {
		return Advice{}, invalid("this question cannot be used to choose a spread")
	}
	res, err := o.stream(ctx, Request{
		System:      advisorSystem(lang),
		Messages:    []Message{{Role: "user", Content: advisorPrompt(question, spreads, lang)}},
		MaxTokens:   o.adviseTokens,
		Temperature: 0.2,
	}, nil)
	if err != nil {
		return Advice{}, err
	}
	return ParseAdvice(res.Text, spreads)
}

// ParseAdvice extracts and validates the JSON answer of the spread advisor.
func ParseAdvice(text string, spreads []SpreadOption) (Advice, error) {
	bad := &Error{Code: CodeBadAdvice, Message: "the model did not return a usable spread", Status: 502}
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return Advice{}, bad
	}
	var raw struct {
		SpreadID string `json:"spreadId"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return Advice{}, bad
	}
	for _, s := range spreads {
		if s.ID == raw.SpreadID {
			return Advice{SpreadID: s.ID, Reason: Clean(Sanitize(raw.Reason), 300)}, nil
		}
	}
	return Advice{}, bad
}
