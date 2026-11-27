package oracle

import (
	"errors"
	"net/http"
)

// Error codes returned to clients.
const (
	CodeInvalidRequest = "invalid_request"
	CodeUnauthorized   = "unauthorized"
	CodeRateLimited    = "rate_limited"
	CodeBusy           = "busy"
	CodeProvider       = "provider_error"
	CodeTimeout        = "timeout"
	CodeCancelled      = "cancelled"
	CodeBadAdvice      = "invalid_advice"
	CodeNotConfigured  = "not_configured"
)

// Error is an error with a stable machine readable code.
type Error struct {
	Code    string
	Message string
	Status  int
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func invalid(msg string) error {
	return &Error{Code: CodeInvalidRequest, Message: msg, Status: http.StatusBadRequest}
}

// ErrNotConfigured is returned by FromEnv when no model is configured.
var ErrNotConfigured = errors.New("oracle: ORACLE_MODEL is not set")

// ProviderError is returned by a Provider when the model API refuses a call.
type ProviderError struct {
	Status  int
	Message string
}

func (e *ProviderError) Error() string {
	if e.Message == "" {
		return "model provider returned an error"
	}
	return "model provider returned an error: " + e.Message
}
