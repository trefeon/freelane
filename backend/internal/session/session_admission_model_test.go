package session

// LB-4 regression: createSessionForModel must stamp the requested model on
// an admission-local COPY, never by mutating the error in place. Pre-fix,
// `rle.Model = model` mutated the shared value, so two concurrent
// EnsureSessionForModel walks for different models raced on one struct
import (
	"freebuff-proxy/backend/internal/upstream"
	"testing"
)

func TestTagAdmissionModelCopies(t *testing.T) {
	shared := &upstream.RateLimitError{Status: "rate_limited", Body: "quota"}
	a := tagAdmissionModel(shared, "model/a")
	b := tagAdmissionModel(shared, "model/b")
	if shared.Model != "" {
		t.Fatalf("shared.Model = %q, want untouched (admission-local copy)", shared.Model)
	}
	if a == shared || b == shared {
		t.Fatalf("tag returned shared pointer, want copy")
	}
	if a.Model != "model/a" || b.Model != "model/b" {
		t.Fatalf("stamps = %q/%q, want model/a + model/b", a.Model, b.Model)
	}
	if a == b {
		t.Fatalf("both tags returned the same pointer, want distinct copies")
	}
	// A refusal that already names a model is returned as-is (read-only).
	named := &upstream.RateLimitError{Status: "rate_limited", Model: "model/x"}
	if got := tagAdmissionModel(named, "model/y"); got != named || got.Model != "model/x" {
		t.Fatalf("named tag = %v, want identical pointer with Model=model/x", got)
	}
	if got := tagAdmissionModel(nil, "model/a"); got != nil {
		t.Fatalf("nil tag = %v, want nil", got)
	}
}
