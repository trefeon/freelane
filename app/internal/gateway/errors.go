// Ported from backend/internal/server/errors.go (M0 slice 7).

package gateway

import (
	"encoding/json"
	"net/http"
)

// openAIError is the OpenAI error body (#19). Per OpenAPI 3.1 specification
// (reference/protocols/openai-openapi/openapi.yaml), message, type, param,
// and code are all standard and always present; param and code are null
// when unset.
//
// M0 slice 7: the legacy hint addendum (a non-standard additive extra
// filled by the config-table-driven defaultHintForCode) is omitted — lands
// with the error-taxonomy slice.
type openAIError struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

// writeJSONError writes an OpenAI-shaped error response.
//
// M0 slice 7: the legacy Retry-After parameter (set in ceil seconds when
// > 0) is omitted — this slice's only caller, relayJSON's 502 path, passed
// 0; it returns with the retry budget in the error-taxonomy slice. The M0
// skeleton's writeError (server.go) stays the plainest handler-level
// rejection envelope until the two writers merge in that slice.
func (s *Server) writeJSONError(w http.ResponseWriter, status int, message, typ, code string) {
	var codeJSON *string
	if code != "" {
		codeJSON = &code
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": openAIError{Message: message, Type: typ, Code: codeJSON},
	})
}
