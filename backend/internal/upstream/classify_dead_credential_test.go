package upstream

import (
	"errors"
	"net/http"
	"testing"
)

// TestClassifyDeadCredential404 pins the live production wedge (2026-10-08):
// a dead pooled credential answers 404 {"error":"Invalid API key or user
// not found"}, not 401. Classified generically it took no cooldown and
// stayed in the rotation, so "Probed 2: 1 ok, 1 rejected" produced an
// endless 502 loop. It must read as an auth rejection so the pool retires
// the token and the surviving tokens carry the load.
func TestClassifyDeadCredential404(t *testing.T) {
	bodies := []string{
		`{"error":"Invalid API key or user not found"}`,
		`{"error":"invalid api key or user not found"}`,
		`{"error":{"message":"Invalid API key or user not found","code":404}}`,
	}
	for _, body := range bodies {
		err := classifyError(http.StatusNotFound, body, http.Header{})
		if !errors.Is(err, ErrAuthRejected) {
			t.Errorf("404 %s = %v, want ErrAuthRejected", body, err)
		}
	}
}

// TestClassify404WithoutCredentialMarkerStaysGeneric is the negative half:
// the auth arm is marker-scoped, so session-liveness and routing 404s keep
// their existing meanings (a session 404 must not retire a healthy token).
func TestClassify404WithoutCredentialMarkerStaysGeneric(t *testing.T) {
	for _, body := range []string{
		`{"error":"not found"}`,
		`{"error":"session not found"}`,
		`{"error":"runid not found"}`,
	} {
		err := classifyError(http.StatusNotFound, body, http.Header{})
		if errors.Is(err, ErrAuthRejected) {
			t.Errorf("404 %s = %v, want generic (marker absent)", body, err)
		}
	}
}
