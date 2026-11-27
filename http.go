package oracle

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxBodyBytes = 64 << 10

// HandlerConfig controls the HTTP layer. The zero value is usable: no
// authentication, no CORS, no limits.
type HandlerConfig struct {
	// AuthToken, when set, must be sent as "Authorization: Bearer <token>".
	AuthToken string
	// AllowOrigins lists origins allowed by CORS, or "*" for any.
	AllowOrigins []string
	// RatePerMinute limits model calls per client address. 0 disables it.
	RatePerMinute int
	// MaxConcurrent limits simultaneous model calls. 0 disables it.
	MaxConcurrent int
	// TrustProxy reads the client address from X-Forwarded-For.
	TrustProxy bool
	// RequestTimeout bounds one model call. Default 120 seconds.
	RequestTimeout time.Duration
}

type handler struct {
	o    *Oracle
	cfg  HandlerConfig
	sem  chan struct{}
	rate *limiter
}

// NewHandler returns an http.Handler that serves the Oracle wire protocol:
//
//	GET  /v1/health
//	POST /v1/interpret
//	POST /v1/follow-up
//	POST /v1/advise
//
// Mount it under any prefix with http.StripPrefix.
func NewHandler(o *Oracle, cfg HandlerConfig) http.Handler {
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 120 * time.Second
	}
	h := &handler{o: o, cfg: cfg}
	if cfg.MaxConcurrent > 0 {
		h.sem = make(chan struct{}, cfg.MaxConcurrent)
	}
	if cfg.RatePerMinute > 0 {
		h.rate = newLimiter(cfg.RatePerMinute)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", h.health)
	mux.HandleFunc("POST /v1/interpret", h.guard(h.interpret))
	mux.HandleFunc("POST /v1/follow-up", h.guard(h.followUp))
	mux.HandleFunc("POST /v1/advise", h.guard(h.advise))
	return h.cors(mux)
}

// ---- wire types ----

type interpretBody struct {
	Spread   string `json:"spread"`
	Question string `json:"question"`
	Cards    []Card `json:"cards"`
	Language string `json:"language"`
	Stream   *bool  `json:"stream"`
}

func (b interpretBody) reading() Reading {
	return Reading{Spread: b.Spread, Question: b.Question, Cards: b.Cards}
}

type followUpBody struct {
	interpretBody
	History []Turn `json:"history"`
	Message string `json:"message"`
}

type adviseBody struct {
	Question string         `json:"question"`
	Spreads  []SpreadOption `json:"spreads"`
	Language string         `json:"language"`
}

// ---- routes ----

func (h *handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"enabled":   h.o != nil && h.o.provider != nil,
		"name":      "Oracle",
		"version":   Version,
		"languages": []string{LangThai, LangEnglish},
	})
}

func (h *handler) interpret(w http.ResponseWriter, r *http.Request) {
	var b interpretBody
	if !decodeBody(w, r, &b) {
		return
	}
	h.respond(w, r, b.Stream, func(ctx context.Context, on func(string) error) (Result, error) {
		return h.o.Interpret(ctx, b.reading(), b.Language, on)
	}, func() error {
		if _, err := b.reading().Normalize(); err != nil {
			return err
		}
		_, err := NormalizeLang(b.Language)
		return err
	})
}

func (h *handler) followUp(w http.ResponseWriter, r *http.Request) {
	var b followUpBody
	if !decodeBody(w, r, &b) {
		return
	}
	h.respond(w, r, b.Stream, func(ctx context.Context, on func(string) error) (Result, error) {
		return h.o.FollowUp(ctx, b.reading(), b.History, b.Message, b.Language, on)
	}, func() error {
		if _, err := b.reading().Normalize(); err != nil {
			return err
		}
		if _, err := NormalizeHistory(b.History); err != nil {
			return err
		}
		if Clean(b.Message, MaxQuestionRunes) == "" {
			return invalid("message is required")
		}
		_, err := NormalizeLang(b.Language)
		return err
	})
}

func (h *handler) advise(w http.ResponseWriter, r *http.Request) {
	var b adviseBody
	if !decodeBody(w, r, &b) {
		return
	}
	if Clean(b.Question, MaxQuestionRunes) == "" {
		writeError(w, invalid("question is required"))
		return
	}
	if _, err := NormalizeSpreads(b.Spreads); err != nil {
		writeError(w, err)
		return
	}
	if _, err := NormalizeLang(b.Language); err != nil {
		writeError(w, err)
		return
	}
	release, ok := h.acquire(w)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.RequestTimeout)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(h.cfg.RequestTimeout + 15*time.Second))
	adv, err := h.o.Advise(ctx, b.Question, b.Spreads, b.Language)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adv)
}

// respond validates first, so malformed requests get a proper status code,
// then runs the model call as a stream or as one JSON document.
func (h *handler) respond(w http.ResponseWriter, r *http.Request, stream *bool,
	run func(context.Context, func(string) error) (Result, error), validate func() error) {
	if err := validate(); err != nil {
		writeError(w, err)
		return
	}
	release, ok := h.acquire(w)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.RequestTimeout)
	defer cancel()
	// Hosts often set a short server WriteTimeout; model calls need longer.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(h.cfg.RequestTimeout + 15*time.Second))

	if stream != nil && !*stream {
		res, err := run(ctx, nil)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	sw := &sseWriter{w: w, rc: http.NewResponseController(w)}
	res, err := run(ctx, func(d string) error { return sw.event("delta", map[string]string{"text": d}) })
	if err != nil {
		if !sw.started {
			writeError(w, err)
			return
		}
		var oe *Error
		if !errors.As(err, &oe) {
			oe = &Error{Code: CodeProvider, Message: "stream failed", Status: 502}
		}
		_ = sw.event("error", map[string]string{"code": oe.Code, "message": oe.Message})
		return
	}
	if !sw.started || res.Safety {
		_ = sw.event("delta", map[string]string{"text": res.Text})
	}
	_ = sw.event("done", res)
}

type sseWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	started bool
}

func (s *sseWriter) event(name string, v any) error {
	if !s.started {
		h := s.w.Header()
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no")
		s.w.WriteHeader(http.StatusOK)
		s.started = true
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(s.w, "event: "+name+"\ndata: "+string(data)+"\n\n"); err != nil {
		return err
	}
	return s.rc.Flush()
}

// ---- middleware ----

func (h *handler) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.cfg.AuthToken != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(h.cfg.AuthToken)) != 1 {
				writeError(w, &Error{Code: CodeUnauthorized, Message: "missing or wrong bearer token", Status: http.StatusUnauthorized})
				return
			}
		}
		if h.rate != nil && !h.rate.allow(h.clientIP(r)) {
			w.Header().Set("Retry-After", "10")
			writeError(w, &Error{Code: CodeRateLimited, Message: "too many requests, try again shortly", Status: http.StatusTooManyRequests})
			return
		}
		next(w, r)
	}
}

func (h *handler) acquire(w http.ResponseWriter) (func(), bool) {
	if h.sem == nil {
		return func() {}, true
	}
	select {
	case h.sem <- struct{}{}:
		return func() { <-h.sem }, true
	default:
		w.Header().Set("Retry-After", "5")
		writeError(w, &Error{Code: CodeBusy, Message: "Oracle is busy, try again shortly", Status: http.StatusServiceUnavailable})
		return nil, false
	}
}

func (h *handler) clientIP(r *http.Request) string {
	if h.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			return strings.TrimSpace(first)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *handler) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && h.originAllowed(origin) {
			hd := w.Header()
			if len(h.cfg.AllowOrigins) == 1 && h.cfg.AllowOrigins[0] == "*" {
				hd.Set("Access-Control-Allow-Origin", "*")
			} else {
				hd.Set("Access-Control-Allow-Origin", origin)
				hd.Add("Vary", "Origin")
			}
			hd.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			hd.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			hd.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) originAllowed(origin string) bool {
	for _, a := range h.cfg.AllowOrigins {
		if a == "*" || a == origin {
			return true
		}
	}
	return false
}

// ---- helpers ----

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeError(w, invalid("body must be valid JSON no larger than 64 KB"))
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, invalid("unexpected trailing data"))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	var oe *Error
	if !errors.As(err, &oe) {
		oe = &Error{Code: CodeProvider, Message: "internal error", Status: http.StatusInternalServerError}
	}
	status := oe.Status
	if status == 499 {
		status = http.StatusRequestTimeout
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": oe.Code, "message": oe.Message}})
}

// ---- rate limiter ----

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu     sync.Mutex
	perSec float64
	burst  float64
	m      map[string]*bucket
	calls  int
}

func newLimiter(perMinute int) *limiter {
	burst := float64(perMinute) / 4
	if burst < 3 {
		burst = 3
	}
	return &limiter{perSec: float64(perMinute) / 60, burst: burst, m: map[string]*bucket{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.calls++
	if l.calls%512 == 0 {
		for k, b := range l.m {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.m, k)
			}
		}
	}
	b, ok := l.m[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.perSec
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
