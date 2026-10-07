package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRuntimeWireFacts(t *testing.T) {
	facts := GetRuntimeWireFacts()
	if facts.VendorVersion == "" {
		t.Fatal("VendorVersion is empty")
	}
	if GetFreebuffCliUA() != facts.FreebuffCliUA {
		t.Fatalf("GetFreebuffCliUA() = %q, want %q", GetFreebuffCliUA(), facts.FreebuffCliUA)
	}

	orig := facts.VendorVersion
	defer SetRuntimeVendorVersion(orig)

	SetRuntimeVendorVersion("0.99.99")
	updated := GetRuntimeWireFacts()
	if updated.VendorVersion != "0.99.99" {
		t.Fatalf("updated VendorVersion = %q, want 0.99.99", updated.VendorVersion)
	}
	if GetFreebuffCliUA() != "Freebuff-CLI/0.99.99" {
		t.Fatalf("updated GetFreebuffCliUA() = %q, want Freebuff-CLI/0.99.99", GetFreebuffCliUA())
	}
}

func TestVersionWatcherMockRegistry(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": "0.3.0",
		})
	}))
	defer mockServer.Close()

	w := NewVersionWatcher(1*time.Minute, nil)
	w.client = mockServer.Client()

	orig := GetRuntimeWireFacts().VendorVersion
	defer SetRuntimeVendorVersion(orig)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Direct check against mock server URL
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, mockServer.URL, nil)
	resp, err := w.client.Do(req)
	if err != nil {
		t.Fatalf("mock request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var pkg npmPackageResponse
	if err := json.NewDecoder(resp.Body).Decode(&pkg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if pkg.Version != "0.3.0" {
		t.Fatalf("version = %q, want 0.3.0", pkg.Version)
	}

	SetRuntimeVendorVersion(pkg.Version)
	if GetRuntimeWireFacts().VendorVersion != "0.3.0" {
		t.Fatalf("VendorVersion = %q, want 0.3.0", GetRuntimeWireFacts().VendorVersion)
	}
}
