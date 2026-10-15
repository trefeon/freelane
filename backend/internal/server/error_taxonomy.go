package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// openAIErrorType maps an internal error code to the OpenAI error `type`
// field at the call sites that route through writeClientError. The type
// follows the OpenAI vocabulary: invalid_request_error for client errors,
// rate_limit_error for 429, server_error for 5xx. Strict tool-calling
// contract failures (strict_tools.go) are client request errors, never
// upstream failures, regardless of status.
func openAIErrorType(status int, code string) string {
	switch code {
	case "strict_violation", "invalid_tool_arguments":
		return "invalid_request_error"
	}
	switch {
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

// defaultHintForCode renders the non-standard additive `hint` field of the
// OpenAI error body (#19) for the codes the surviving surfaces write. The
// pool-era hints (tokens, sessions, upstream gates) died with the pooled
// transport; the lane codes carry their own copy in the message.
func defaultHintForCode(code, message string) string {
	lowerMsg := strings.ToLower(message)
	switch {
	case code == "invalid_api_key" || strings.Contains(lowerMsg, "invalid api key"):
		return "Missing or wrong credential: pass a client API key as Authorization: Bearer <key> or x-api-key."
	case code == "missing_bearer_token":
		return "Missing credential: pass a client API key in Authorization: Bearer <key>"
	case code == "strict_violation":
		return "A tool declared strict:true but its schema does not meet the strict contract: parameters must be type object with every property listed in required and additionalProperties false."
	case code == "invalid_tool_arguments":
		return "The model returned unusable arguments for a tool declared strict:true. Retry the turn; a strict tool's arguments must be a JSON object."
	case code == "model_not_found":
		return "Check available models via GET /v1/models"
	default:
		return ""
	}
}

// chatErrClass buckets a lane error into the trace error column. A canceled
// downstream client gets its own bucket: the access line keeps a 200 default
// when nothing was (or could be) written, so a generic "error" would render
// a context-free "ERROR 200" on the dashboard. Lane refusals carry their
// classified kind (lanewire), so the trace reads the same vocabulary the
// client wire does.
func chatErrClass(err error) string {
	if errors.Is(err, context.Canceled) {
		return "client_canceled"
	}
	return "error"
}

// isAnthropicRequest reports whether the incoming request is destined for the
// Anthropic Messages surface (/v1/messages) or carries Anthropic headers.
func isAnthropicRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/v1/messages") {
		return true
	}
	if r.Header.Get("anthropic-version") != "" || r.Header.Get("anthropic-api-key") != "" {
		return true
	}
	return false
}

// anthropicErrorType maps HTTP status code and internal error code to standard
// Anthropic error types per reference/protocols/anthropic-sdk-typescript.
func anthropicErrorType(status int, code string) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusNotFound:
		return "not_found_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "api_error"
	default:
		return "invalid_request_error"
	}
}
