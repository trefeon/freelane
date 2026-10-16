package gateway_test

// Ported harness for the M0 slice: the old stack (backend/internal/server/
// teststack_test.go) wired a mock lane, the real lane registry and the real
// server together. This slice wires the same shape over the rewrite's
// gateway package, minus everything M0 does not have yet.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"freelane/app/internal/gateway"
	"freelane/app/internal/testutil"
)

// modelA is the id the shared harness lane serves for surface tests; every
// test that does not care which lane carries the turn sends it.
const modelA = "deepseek/deepseek-v4-flash"

// harnessLaneModels is the model catalog the harness lanes serve. M0 carries
// a single id: the wide permissive superset the old harness declared existed
// so tests could assert on a surface rather than on lane routing, and the
// real catalog (with its probe-measured spec-lock facts) arrives with the
// lane-config slice.
func harnessLaneModels() []gateway.ModelDef {
	return []gateway.ModelDef{{
		ID:        modelA,
		Streaming: true,
		Reasoning: true,
		Vision:    true,
	}}
}

// newTestServer builds the harness: one lane per mock lane server, behind one
// httptest server. The FIRST lane owns the bare ids the tests send; any
// additional lane gets namespaced ids so the registry's uniqueness rule holds
// (a bare upstream id may belong to only one lane).
func newTestServer(t *testing.T, mocks ...*testutil.MockLane) (*httptest.Server, *gateway.Registry) {
	t.Helper()
	reg := gateway.New()
	for i, mock := range mocks {
		laneID := "testlane"
		defs := harnessLaneModels()
		if i > 0 {
			laneID = fmt.Sprintf("testlane%d", i)
			for j := range defs {
				defs[j].ID = laneID + "/" + defs[j].ID
				defs[j].Alias = ""
			}
		}
		lane := gateway.Lane{
			ID:            laneID,
			BaseURL:       mock.URL(),
			ChatPath:      "/chat/completions",
			ResponsesPath: "/responses",
			MessagesPath:  "/messages",
			Auth:          "",
			Models:        defs,
		}
		if err := reg.Register(lane); err != nil {
			t.Fatalf("harness lane registration: %v", err)
		}
	}
	ts := httptest.NewServer(gateway.NewServer(reg).Handler())
	t.Cleanup(ts.Close)
	return ts, reg
}

// testClient bounds every harness request so a wedged relay fails the test
// instead of the whole suite until the go-test timeout.
var testClient = &http.Client{Timeout: 30 * time.Second}

// doJSON performs one request and returns the response plus its full body.
func doJSON(t *testing.T, method, url string, body []byte, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := testClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

// truncate shortens a body for failure messages.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return fmt.Sprintf("%s…(%d bytes)", s[:n], len(s))
}
