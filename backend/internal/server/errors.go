package server

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"
)

// openAIError is the OpenAI error body with an optional human-readable hint (#19).
// Per OpenAPI 3.1 specification (reference/protocols/openai-openapi/openapi.yaml),
// message, type, param, and code are all standard and always present;
// param and code are null when unset. hint is a non-standard additive extra.
type openAIError struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
	Hint    string  `json:"hint,omitempty"`
}

// writeJSONError writes an OpenAI-shaped error response. Retry-After is set
// (in ceil seconds) only when retryAfter > 0.
func (s *Server) writeJSONError(w http.ResponseWriter, status int, message, typ, code string, retryAfter time.Duration) {
	s.writeJSONErrorWithHint(w, status, message, typ, code, "", retryAfter)
}

func (s *Server) writeJSONErrorWithHint(w http.ResponseWriter, status int, message, typ, code, hint string, retryAfter time.Duration) {
	if hint == "" {
		hint = defaultHintForCode(code, message)
	}
	var codeJSON *string
	if code != "" {
		codeJSON = &code
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if retryAfter > 0 {
		h.Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": openAIError{Message: message, Type: typ, Code: codeJSON, Hint: hint},
	})
}

// writeClientError writes an error response in the envelope the request's
// wire expects: the OpenAI shape for /v1/chat/completions and /v1/responses,
// the Anthropic shape for /v1/messages. The Retry-After ceiling is computed
// once here, so every dispatch site shares one rounding rule (issue #253).
func (s *Server) writeClientError(w http.ResponseWriter, r *http.Request, status int, message, code string, retryAfter time.Duration) {
	if retryAfter > 0 {
		retrySec := int(math.Ceil(retryAfter.Seconds()))
		if retrySec < 1 {
			retrySec = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
	}
	if isAnthropicRequest(r) {
		// retryAfter is passed as 0: the header is already written above.
		s.writeAnthropicError(w, r, status, message, code, 0)
		return
	}
	s.writeJSONErrorWithHint(w, status, message, openAIErrorType(status, code), code, "", 0)
}
