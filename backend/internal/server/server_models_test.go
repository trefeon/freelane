package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"freelane/backend/internal/config"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/testutil"
)

// harnessCatalogRows is the number of models the shared harness lane serves
// (teststack_test.go harnessLaneModels): the lane-only /v1/models surface is
// exactly one row per registered lane model, so every catalog-count
// assertion below pins this number.
const harnessCatalogRows = 21

func TestUnknownModel(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	for _, tc := range []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"unknown_model", `{"model":"no/such-model","messages":[{"role":"user","content":"hi"}]}`, http.StatusNotFound, "model_not_found"},
		{"missing_model", `{"messages":[{"role":"user","content":"hi"}]}`, http.StatusBadRequest, "model_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", []byte(tc.body), nil)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tc.wantStatus, data)
			}
			if !strings.Contains(string(data), tc.wantCode) {
				t.Errorf("body missing %s: %s", tc.wantCode, data)
			}
		})
	}

	// An id no lane owns is refused before any lane call.
	if got := mock.RequestCount(); got != 0 {
		t.Errorf("lane requests = %d, want 0 (unknown/missing model is refused before the lane)", got)
	}
}

// TestModelsEndpoint pins the OpenAI model-list shape over the keyless lane
// catalog: one row per registered lane model, carrying what is true of it
// (the lane identity and the measured spec-lock numbers) and never a pool
// entitlement field (ADR docs/decisions/keyless-lanes.md). created is pinned
// to server start so every row matches.
func TestModelsEndpoint(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			ID        string `json:"id"`
			Object    string `json:"object"`
			Created   int64  `json:"created"`
			OwnedBy   string `json:"owned_by"`
			Available bool   `json:"available"`
			Status    string `json:"status"`
			Lane      string `json:"lane"`
			Context   int    `json:"context_length"`
			MaxOutput int    `json:"max_output_tokens"`
			Tiers     any    `json:"tiers"`
			Offer     any    `json:"offer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, data)
	}
	if out.Object != "list" {
		t.Errorf("object = %q, want list", out.Object)
	}
	if len(out.Data) != harnessCatalogRows {
		t.Errorf("models = %d, want %d (the harness lane catalog)", len(out.Data), harnessCatalogRows)
	}
	for i, m := range out.Data {
		if m.ID == "" || m.Object != "model" || m.OwnedBy == "" {
			t.Errorf("model %d malformed: %+v", i, m)
		}
		// A lane row is advertised under its canonical `<lane>/<id>` name —
		// the id a client sends back — carrying its lane identity and the
		// measured spec-lock numbers; the surface has no tier/offer rows left.
		if !strings.HasPrefix(m.ID, "testlane/") || len(strings.TrimPrefix(m.ID, "testlane/")) == 0 {
			t.Errorf("model %d id = %q, want the canonical testlane/… namespace", i, m.ID)
		}
		if m.Status != "lane" || m.Lane != "testlane" || m.OwnedBy != "testlane" {
			t.Errorf("model %s ownership = status %q lane %q owned_by %q, want lane/testlane/testlane", m.ID, m.Status, m.Lane, m.OwnedBy)
		}
		if !m.Available {
			t.Errorf("model %s available = false, want true on a lane row", m.ID)
		}
		if m.Context <= 0 || m.MaxOutput <= 0 {
			t.Errorf("model %s spec lock = ctx %d out %d, want positive numbers", m.ID, m.Context, m.MaxOutput)
		}
		if m.Tiers != nil || m.Offer != nil {
			t.Errorf("model %s carries pool entitlement fields: tiers=%v offer=%v", m.ID, m.Tiers, m.Offer)
		}
		if m.Created != out.Data[0].Created {
			t.Errorf("model %d created = %d, want %d (pinned to server start)", i, m.Created, out.Data[0].Created)
		}
	}
	if out.Data[0].Created <= 0 || out.Data[0].Created > time.Now().Unix() {
		t.Errorf("created = %d, not a plausible server-start timestamp", out.Data[0].Created)
	}
}

// codexModelInfoStrict mirrors the serde-required ModelInfo rows codex-rs
// demands (codex-rs/protocol/src/openai_models.rs:392-483; reference/agents/
// codex/WIRE-NOTES.md §8). DisallowUnknownFields decoding proves
// the wire rows are exactly this set — no legacy {id,object,…} fields leak in.
type codexModelInfoStrict struct {
	Slug                     string `json:"slug"`
	DisplayName              string `json:"display_name"`
	SupportedReasoningLevels []struct {
		Effort      string `json:"effort"`
		Description string `json:"description"`
	} `json:"supported_reasoning_levels"`
	ShellType        string `json:"shell_type"`
	Visibility       string `json:"visibility"`
	SupportedInAPI   bool   `json:"supported_in_api"`
	Priority         int    `json:"priority"`
	SupportVerbosity bool   `json:"support_verbosity"`
	TruncationPolicy struct {
		Mode  string `json:"mode"`
		Limit int64  `json:"limit"`
	} `json:"truncation_policy"`
	ExperimentalSupportedTools []string `json:"experimental_supported_tools"`
	InputModalities            []string `json:"input_modalities"`
	BaseInstructions           string   `json:"base_instructions"`
}

// TestConformanceCodexModelsStrictModelInfo pins the Codex /v1/models wire
// (reference/agents/codex/WIRE-NOTES.md §8): with a client_version query
// param (codex always sends it — codex-rs codex-api/src/endpoint/models.rs:
// 31-35) the endpoint must return strict ModelInfo rows under the
// {"models": […]} envelope. A minimal {id,object,…} shape fails codex serde
// and it silently falls back to its bundled catalog, hiding our model ids,
// so every serde-required field is asserted present per row.
func TestConformanceCodexModelsStrictModelInfo(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models?client_version=codex-cli-0.150", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		Models []codexModelInfoStrict `json:"models"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("codex ModelInfo decode failed (serde parity): %v: %s", err, data)
	}
	if len(out.Models) == 0 {
		t.Fatal("codex response carried no model rows")
	}
	// Presence check: every serde-required key must be in each raw row
	// (missing keys decode to zero values silently in struct decoding).
	var raw struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("raw decode: %v: %s", err, data)
	}
	required := []string{
		"slug", "display_name", "supported_reasoning_levels", "shell_type",
		"visibility", "supported_in_api", "priority", "support_verbosity",
		"truncation_policy", "experimental_supported_tools", "input_modalities",
		"base_instructions",
	}
	for i, row := range raw.Models {
		for _, k := range required {
			if _, ok := row[k]; !ok {
				t.Errorf("model %d missing serde-required %q", i, k)
			}
		}
	}
	// The codex slug set must be exactly the ids the legacy shape lists:
	// every lane row is servable by construction, so the two surfaces agree
	// on membership and differ only in shape.
	resp2, data2 := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("legacy models status = %d: %s", resp2.StatusCode, data2)
	}
	var legacy struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data2, &legacy); err != nil {
		t.Fatalf("legacy decode: %v: %s", err, data2)
	}
	legacyIDs := make(map[string]bool, len(legacy.Data))
	for _, m := range legacy.Data {
		legacyIDs[m.ID] = true
	}
	if len(out.Models) != len(legacy.Data) {
		t.Fatalf("codex rows = %d, want the %d legacy lane ids", len(out.Models), len(legacy.Data))
	}
	codexIDs := make(map[string]bool, len(out.Models))
	for i, m := range out.Models {
		if m.Slug == "" {
			t.Errorf("model %d: slug empty", i)
			continue
		}
		codexIDs[m.Slug] = true
		if !legacyIDs[m.Slug] {
			t.Errorf("model %d: slug %q not in the legacy catalog set", i, m.Slug)
		}
		if m.DisplayName == "" {
			t.Errorf("model %s: display_name empty", m.Slug)
		}
		if len(m.SupportedReasoningLevels) == 0 {
			t.Errorf("model %s: supported_reasoning_levels empty (serde-required Vec)", m.Slug)
		}
		for _, lvl := range m.SupportedReasoningLevels {
			if lvl.Effort == "" || lvl.Description == "" {
				t.Errorf("model %s: empty reasoning preset %+v", m.Slug, lvl)
			}
		}
		if m.ShellType != "unified_exec" {
			t.Errorf("model %s: shell_type = %q, want unified_exec", m.Slug, m.ShellType)
		}
		if m.Visibility != "list" {
			t.Errorf("model %s: visibility = %q, want list", m.Slug, m.Visibility)
		}
		if !m.SupportedInAPI {
			t.Errorf("model %s: supported_in_api = false, want true", m.Slug)
		}
		if m.Priority != 0 {
			t.Errorf("model %s: priority = %d, want 0", m.Slug, m.Priority)
		}
		if !m.SupportVerbosity {
			t.Errorf("model %s: support_verbosity = false, want true", m.Slug)
		}
		if m.TruncationPolicy.Mode != "tokens" || m.TruncationPolicy.Limit <= 0 {
			t.Errorf("model %s: truncation_policy = %+v, want tokens with positive limit", m.Slug, m.TruncationPolicy)
		}
		if m.ExperimentalSupportedTools == nil {
			t.Errorf("model %s: experimental_supported_tools missing (deserializes nil)", m.Slug)
		}
		if len(m.InputModalities) != 2 || m.InputModalities[0] != "text" || m.InputModalities[1] != "image" {
			t.Errorf("model %s: input_modalities = %v, want [text image]", m.Slug, m.InputModalities)
		}
	}
	for _, m := range legacy.Data {
		if !codexIDs[m.ID] {
			t.Errorf("legacy lane id %q missing from the codex rows", m.ID)
		}
	}
}

// TestConformanceModelsWithoutClientVersionKeepsOpenAIShape pins zero
// regression for every non-Codex client: no client_version query param (or an
// empty one — only a real version string switches shapes) means the legacy
// {"object":"list","data":[…]} rows, and never a leaked codex-only field.
func TestConformanceModelsWithoutClientVersionKeepsOpenAIShape(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	for _, url := range []string{ts.URL + "/v1/models", ts.URL + "/v1/models?client_version="} {
		resp, data := doJSON(t, http.MethodGet, url, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200: %s", url, resp.StatusCode, data)
		}
		var out struct {
			Object string `json:"object"`
			Data   []struct {
				ID        string `json:"id"`
				Object    string `json:"object"`
				Created   int64  `json:"created"`
				OwnedBy   string `json:"owned_by"`
				Available bool   `json:"available"`
				Status    string `json:"status"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("%s not JSON: %v: %s", url, err, data)
		}
		if out.Object != "list" || len(out.Data) == 0 {
			t.Fatalf("%s object = %q, models = %d, want list/non-empty", url, out.Object, len(out.Data))
		}
		for i, m := range out.Data {
			// The shape assertions here are the OpenAI row fields plus the
			// pinned created stamp; a lane row is always available (there is
			// no entitlement that could gate it).
			if m.ID == "" || m.Object != "model" || m.OwnedBy == "" || m.Status == "" {
				t.Errorf("%s model %d malformed legacy row: %+v", url, i, m)
			}
			if m.Created != out.Data[0].Created {
				t.Errorf("%s model %d created = %d, want %d (pinned to server start)", url, i, m.Created, out.Data[0].Created)
			}
		}
		var raw struct {
			Object string                       `json:"object"`
			Data   []map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("%s raw decode: %v", url, err)
		}
		for i, row := range raw.Data {
			if _, ok := row["slug"]; ok {
				t.Errorf("%s model %d leaked codex slug into the OpenAI shape", url, i)
			}
			if _, ok := row["shell_type"]; ok {
				t.Errorf("%s model %d leaked codex shell_type into the OpenAI shape", url, i)
			}
		}
	}
}

func TestHealthz(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/healthz", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		UptimeSeconds float64 `json:"uptime_seconds"`
		Models        int     `json:"models"`
		Lanes         int     `json:"lanes"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, data)
	}
	if out.Models != harnessCatalogRows {
		t.Errorf("models = %d, want %d (the harness lane catalog)", out.Models, harnessCatalogRows)
	}
	if out.Lanes != 1 {
		t.Errorf("lanes = %d, want 1", out.Lanes)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	body := string(data)
	for _, want := range []string{
		"freelane_proxy_uptime_seconds",
		"freelane_proxy_models_total",
		"freelane_proxy_lanes_total",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %s: %s", want, body)
		}
	}
}

// TestModelsAllowList verifies MODELS_ALLOW prunes /v1/models to exactly the
// allowlisted ids so picker clients never auto-select a model that 404s. The
// list advertises canonical `<lane>/<upstream-id>` ids, so those are what the
// allowlist must name.
func TestModelsAllowList(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) {
		c.ModelsAllow = []string{"testlane/deepseek/deepseek-v4-flash", "testlane/openai/gpt-6-luna"}
	}, mock)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("models is not JSON: %v: %s", err, data)
	}
	seen := map[string]bool{}
	for _, m := range out.Data {
		if m.ID != "testlane/deepseek/deepseek-v4-flash" && m.ID != "testlane/openai/gpt-6-luna" {
			t.Errorf("model %q listed outside MODELS_ALLOW", m.ID)
		}
		seen[m.ID] = true
	}
	if !seen["testlane/deepseek/deepseek-v4-flash"] || !seen["testlane/openai/gpt-6-luna"] {
		t.Errorf("allowlisted models missing from /v1/models: %v", seen)
	}
	if len(out.Data) != 2 {
		t.Errorf("model count = %d, want 2 (allowlisted only)", len(out.Data))
	}
}

// TestModelsAllowRejectsChat pins the chat rejection for an id the gateway
// never serves: the -max variant is no lane's id, so even under MODELS_ALLOW
// it is a 404 model_not_found ("does not exist"), answered before any lane
// call.
func TestModelsAllowRejectsChat(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) {
		c.ModelsAllow = []string{"testlane/deepseek/deepseek-v4-flash"}
	}, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody("deepseek/deepseek-v4-flash-max"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("chat status = %d, want 404: %s", resp.StatusCode, data)
	}
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("error body is not JSON: %v: %s", err, data)
	}
	if out.Error.Code != "model_not_found" {
		t.Errorf("error.code = %q, want model_not_found", out.Error.Code)
	}
	if got := mock.RequestCount(); got != 0 {
		t.Errorf("lane requests = %d, want 0 (an unknown id never reaches the lane)", got)
	}
}

// TestModelsAllowRejectsUnlisted pins the allowlist contract: a registered
// model id outside the list is rejected — with the refusal copy naming what
// is available (the canonical lane ids) — before any lane call, so an
// unlisted id never reaches upstream.
func TestModelsAllowRejectsUnlisted(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) {
		c.ModelsAllow = []string{"testlane/deepseek/deepseek-v4-flash"}
	}, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody("openai/gpt-6-luna"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("chat (unlisted) status = %d, want 400: %s", resp.StatusCode, data)
	}
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("error body is not JSON: %v: %s", err, data)
	}
	if out.Error.Code != "model_unavailable" {
		t.Errorf("error.code = %q, want model_unavailable", out.Error.Code)
	}
	if !strings.Contains(out.Error.Message, "Available models: testlane/deepseek/deepseek-v4-flash") {
		t.Errorf("error.message = %q, want the available-models notice", out.Error.Message)
	}
	if got := mock.RequestCount(); got != 0 {
		t.Errorf("lane requests = %d, want 0 (a refused model never reaches the lane)", got)
	}
}

// TestModelsAllowPassthrough pins the allowlist interaction: no auto-upgrade
// exists, so an allowlisted canonical id serves exactly itself, an id no lane
// owns stays a 404 (never an implicit -max expansion), and the catalog always
// stays exactly the MODELS_ALLOW list.
func TestModelsAllowPassthrough(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-max", 1, `"choices":[{"index":0,"delta":{"content":"ping"},"finish_reason":"stop"}]`))
	ts, _ := newTestServerCfg(t, nil, func(c *config.Config) {
		c.ModelsAllow = []string{"testlane/openai/gpt-6-luna"}
	}, mock)

	// The allowlisted canonical id is served as-is (no -max upgrade).
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody("testlane/openai/gpt-6-luna"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat (allowlisted) status = %d, want 200: %s", resp.StatusCode, data)
	}
	// A -max id no lane owns stays a 404 (no implicit expansion).
	resp, data = doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody("testlane/deepseek/deepseek-v4-pro-max"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("chat (unknown -max) status = %d, want 404: %s", resp.StatusCode, data)
	}
	// A registered model outside the list stays rejected.
	resp, data = doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("chat (disallowed) status = %d, want 400: %s", resp.StatusCode, data)
	}

	// /v1/models lists exactly the allowlist, nothing else.
	resp, data = doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("models is not JSON: %v: %s", err, data)
	}
	listed := map[string]bool{}
	for _, m := range out.Data {
		listed[m.ID] = true
	}
	if !listed["testlane/openai/gpt-6-luna"] {
		t.Errorf("/v1/models missing allowlisted id testlane/openai/gpt-6-luna: %v", listed)
	}
	if listed["testlane/deepseek/deepseek-v4-pro-max"] {
		t.Errorf("/v1/models leaked an unknown -max variant: %v", listed)
	}
	if len(out.Data) != 1 {
		t.Errorf("model count = %d, want 1 (allowlist only)", len(out.Data))
	}
}

// TestModelsAllowEmptyIsOpen verifies an empty allowlist keeps current
// behavior: every lane model is served and listed.
func TestModelsAllowEmptyIsOpen(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-open", 1, `"choices":[{"index":0,"delta":{"content":"ping"},"finish_reason":"stop"}]`))
	ts, _ := newTestServer(t, nil, mock)

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, want 200: %s", resp.StatusCode, data)
	}
	resp, data = doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models status = %d, want 200: %s", resp.StatusCode, data)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("models is not JSON: %v: %s", err, data)
	}
	if len(out.Data) != harnessCatalogRows {
		t.Errorf("model count = %d, want %d (nothing pruned without MODELS_ALLOW)", len(out.Data), harnessCatalogRows)
	}
	var hasModelA bool
	for _, m := range out.Data {
		hasModelA = hasModelA || m.ID == "testlane/"+modelA
	}
	if !hasModelA {
		t.Errorf("full catalog missing model testlane/%s", modelA)
	}
}

// TestModelRetrieve pins the single-model surface over the lane catalog: a
// registered canonical lane id returns the same lane row the list renders
// (echoing the requested path id), and an id no lane owns is a 404
// model_not_found.
func TestModelRetrieve(t *testing.T) {
	mock := testutil.NewLane()
	defer mock.Close()
	ts, _ := newTestServer(t, nil, mock)

	const canonical = "testlane/" + modelA
	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models/"+canonical, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retrieve status = %d, want 200: %s", resp.StatusCode, data)
	}
	var row struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Status  string `json:"status"`
		Lane    string `json:"lane"`
		OwnedBy string `json:"owned_by"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		t.Fatalf("retrieve body is not JSON: %v: %s", err, data)
	}
	if row.ID != canonical || row.Object != "model" || row.Status != "lane" || row.Lane != "testlane" || row.OwnedBy != "testlane" {
		t.Errorf("retrieve row = %+v, want %s as a testlane lane row", row, canonical)
	}

	resp, data = doJSON(t, http.MethodGet, ts.URL+"/v1/models/no/such-model", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown retrieve status = %d, want 404: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "model_not_found") {
		t.Errorf("unknown retrieve body missing model_not_found: %s", data)
	}
}

// TestMetricsFamiliesContract pins the /metrics exposition contract: the
// EXACT set of Prometheus families — presence AND absence of unknown
// additions, so a new family forces a conscious update here. The expected
// list mirrors handleMetrics (server/health.go): process/catalog/limiter
// gauges and counters, plus the ring-conditional log_events_total. The
// pooled series (per-token messages/requests/quota/session) died with the
// pooled transport (docs/decisions/freebuff-removal.md). The contract covers
// the live namespace only.
func TestMetricsFamiliesContract(t *testing.T) {
	// metricsFamilies maps family name -> TYPE value (the full contract
	// minus the ring-conditional log_events_total).
	metricsFamilies := map[string]string{
		"freelane_proxy_uptime_seconds":            "gauge",
		"freelane_proxy_models_total":              "gauge",
		"freelane_proxy_lanes_total":               "gauge",
		"freelane_proxy_rate_limit_rejected_total": "counter",
	}

	// assertFamilies checks every expected family has a HELP and a TYPE
	// line with the pinned type, and fails on ANY family not in want —
	// additions must be a conscious contract update.
	assertFamilies := func(t *testing.T, body string, want map[string]string) {
		t.Helper()
		help := map[string]bool{}
		typ := map[string]string{}
		for _, line := range strings.Split(body, "\n") {
			switch {
			case strings.HasPrefix(line, "# HELP "):
				name := strings.TrimSpace(strings.TrimPrefix(line, "# HELP "))
				if i := strings.IndexByte(name, ' '); i >= 0 {
					name = name[:i]
				}
				help[name] = true
			case strings.HasPrefix(line, "# TYPE "):
				rest := strings.TrimSpace(strings.TrimPrefix(line, "# TYPE "))
				name, tval, ok := strings.Cut(rest, " ")
				if !ok {
					t.Fatalf("malformed TYPE line %q", line)
				}
				typ[name] = tval
			}
		}
		for name, wantType := range want {
			if !help[name] {
				t.Errorf("family %s missing from /metrics HELP set", name)
			}
			gotType, ok := typ[name]
			if !ok {
				t.Errorf("family %s missing from /metrics TYPE set", name)
			} else if gotType != wantType {
				t.Errorf("family %s TYPE = %q, want %q", name, gotType, wantType)
			}
		}
		for name := range help {
			if _, ok := want[name]; !ok {
				t.Errorf("unknown family %s added to /metrics HELP (update TestMetricsFamiliesContract consciously)", name)
			}
		}
		for name := range typ {
			if _, ok := want[name]; !ok {
				t.Errorf("unknown family %s has a /metrics TYPE (update TestMetricsFamiliesContract consciously)", name)
			}
		}
	}

	populatedChatBody := func(mock *testutil.MockLane) {
		mock.ChatBody = testutil.SSEEvent(chunk("chatcmpl-fam", 1, `"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":null}]`)) +
			testutil.SSEEvent(chunk("chatcmpl-fam", 1, `"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`)) +
			"data: [DONE]\n\n"
	}

	t.Run("exact families on a populated server", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		populatedChatBody(mock)
		ts, _ := newTestServer(t, nil, mock)

		// Populate: one successful streamed chat.
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat status = %d, want 200: %s", resp.StatusCode, data)
		}

		resp, data = doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("metrics status = %d, want 200", resp.StatusCode)
		}
		body := string(data)
		assertFamilies(t, body, metricsFamilies)
		// The populated server's model gauge must equal the lane catalog.
		if !strings.Contains(body, "freelane_proxy_models_total 21") {
			t.Errorf("populated server missing models_total 21:\n%s", body)
		}
		// No ring wired: the log-ring family must be absent.
		if strings.Contains(body, "freelane_proxy_log_events_total") {
			t.Error("log_events_total emitted without a dashboard log ring")
		}
	})

	t.Run("dashboard log ring adds exactly the log_events family", func(t *testing.T) {
		mock := testutil.NewLane()
		defer mock.Close()
		populatedChatBody(mock)
		ring := logring.NewHandler(slog.NewTextHandler(io.Discard, nil), 500)
		ts, _ := newTestServerWithLogger(t, nil, slog.New(ring), ring, mock)

		// One chat so the ring holds records (chat request/routing/done).
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", chatBody(modelA), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat status = %d, want 200: %s", resp.StatusCode, data)
		}

		resp, data = doJSON(t, http.MethodGet, ts.URL+"/metrics", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("metrics status = %d, want 200", resp.StatusCode)
		}
		body := string(data)
		want := map[string]string{"freelane_proxy_log_events_total": "counter"}
		for name, tval := range metricsFamilies {
			want[name] = tval
		}
		assertFamilies(t, body, want)
		if !strings.Contains(body, `freelane_proxy_log_events_total{level="info",msg="chat request"}`) {
			t.Errorf("log_events_total missing the chat request row:\n%s", body)
		}
	})
}
