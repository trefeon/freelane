package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"freelane/backend/internal/config"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/lanewire/testmock"
	"freelane/backend/internal/server"
	"freelane/backend/internal/testutil"
)

// laneModelUpstream is the lane's OWN upstream id. A client never sends it
// bare: it sends the namespaced id or the short alias.
const (
	laneModelUpstream = "vendor/model:free"
	laneModelID       = "mocklane/vendor/model:free"
	laneModelAlias    = "mock-fast"
)

const laneStreamFrames = "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

// modelsEnvelope is the /v1/models wire shape, typed for the assertions below.
type modelsEnvelope struct {
	Data []struct {
		ID           string `json:"id"`
		Lane         string `json:"lane"`
		OwnedBy      string `json:"owned_by"`
		Status       string `json:"status"`
		ContextLen   int    `json:"context_length"`
		MaxOutput    int    `json:"max_output_tokens"`
		SupportsTool bool   `json:"supports_tools"`
		DirectOnly   bool   `json:"direct_only"`
		Tiers        any    `json:"tiers"`
		Offer        any    `json:"offer"`
	} `json:"data"`
}

// newLaneRegistry builds a one-lane registry pointed at a mock keyless lane.
func newLaneRegistry(t *testing.T, mockLane *testmock.Server) *lanes.Registry {
	t.Helper()
	r := lanes.New()
	err := r.Register(lanes.Lane{
		ID:         "mocklane",
		BaseURL:    mockLane.URL(),
		ChatPath:   "/chat/completions",
		Auth:       lanes.AuthNone,
		ProbeEvery: 15 * time.Minute,
		DirectOnly: true,
		Models: []lanes.ModelDef{{
			ID:              laneModelUpstream,
			Alias:           laneModelAlias,
			Shapes:          []lanes.Shape{lanes.ShapeChat},
			ContextTokens:   128000,
			MaxOutputTokens: 4096,
			Tools:           true,
			Streaming:       true,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// newLaneServer wires the real stack with a lane registry installed.
func newLaneServer(t *testing.T, reg *lanes.Registry, mocks ...*testutil.MockLane) *httptest.Server {
	t.Helper()
	mut := func(c *config.Config) { c.AdminToken = config.DefaultAdminToken }
	srv, _ := server.NewTestServerStack(t, nil, mocks, mut, nil, nil, server.WithLanes(reg))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func laneChatBody(model string) []byte {
	return []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"ping"}],"stream":true}`)
}

// TestModelsSurfaceIsUnchangedWithNoLanesRegistered pins the empty-lane
// surface: with no lane registered, /v1/models is the plain OpenAI list
// envelope over an EMPTY data array — deterministic across two independently
// built stacks, no lane-derived envelope key, and no row at all (the pooled
// catalog died with the vendor, docs/decisions/freebuff-removal.md). The
// test name is kept: the empty lane table is a valid shipped state, and this
// pins exactly what it serves.
func TestModelsSurfaceIsUnchangedWithNoLanesRegistered(t *testing.T) {
	ts := newLaneServer(t, lanes.New())

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}

	// Two independently built stacks — the default registry and an explicitly
	// empty one — must agree byte for byte once the one per-process field is
	// normalized away.
	other := newLaneServer(t, lanes.Default())
	_, otherData := doJSON(t, http.MethodGet, other.URL+"/v1/models", nil, nil)
	if normalizeModels(t, data) != normalizeModels(t, otherData) {
		t.Fatalf("models surface differs between the default and an explicitly empty lane registry:\n%s\n%s", data, otherData)
	}

	// The envelope must be the OpenAI list shape with no lane section bolted on.
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatalf("unmarshal /v1/models: %v", err)
	}
	if _, ok := envelope["lanes"]; ok {
		t.Error("the empty lane table emitted a \"lanes\" envelope key")
	}
	var rows []map[string]any
	if err := json.Unmarshal(envelope["data"], &rows); err != nil {
		t.Fatalf("unmarshal data: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("the empty lane table listed %d rows, want none: %v", len(rows), rows)
	}
}

// normalizeModels zeroes the one genuinely per-process field so two stacks can
// be compared byte for byte on everything else.
func normalizeModels(t *testing.T, body []byte) string {
	t.Helper()
	var envelope modelsEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal /v1/models: %v", err)
	}
	raw := make([]map[string]any, 0, len(envelope.Data))
	for _, row := range envelope.Data {
		var m map[string]any
		if err := json.Unmarshal(mustJSON(t, row), &m); err != nil {
			t.Fatalf("unmarshal row: %v", err)
		}
		delete(m, "created")
		raw = append(raw, m)
	}
	canonical, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return string(canonical)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A registered lane model is advertised with the facts measured about it, and
// never with a pool entitlement it does not have.
func TestLaneModelIsAdvertisedWithItsMeasuredSpecLock(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	ts := newLaneServer(t, newLaneRegistry(t, laneMock))
	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var envelope modelsEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatalf("unmarshal /v1/models: %v", err)
	}
	var found *struct {
		ID           string `json:"id"`
		Lane         string `json:"lane"`
		OwnedBy      string `json:"owned_by"`
		Status       string `json:"status"`
		ContextLen   int    `json:"context_length"`
		MaxOutput    int    `json:"max_output_tokens"`
		SupportsTool bool   `json:"supports_tools"`
		DirectOnly   bool   `json:"direct_only"`
		Tiers        any    `json:"tiers"`
		Offer        any    `json:"offer"`
	}
	for i := range envelope.Data {
		if envelope.Data[i].ID == laneModelID {
			found = &envelope.Data[i]
		}
	}
	if found == nil {
		t.Fatalf("/v1/models does not advertise %q: %s", laneModelID, data)
	}
	if found.Lane != "mocklane" || found.OwnedBy != "mocklane" {
		t.Errorf("lane row ownership = lane %q owned_by %q, want mocklane", found.Lane, found.OwnedBy)
	}
	if found.ContextLen != 128000 || found.MaxOutput != 4096 || !found.SupportsTool {
		t.Errorf("lane row spec lock = ctx %d out %d tools %v, want the measured 128000/4096/true",
			found.ContextLen, found.MaxOutput, found.SupportsTool)
	}
	if !found.DirectOnly {
		t.Error("lane row lost its direct-only flag; a 429 copy would advise an egress the lane cannot take")
	}
	if found.Tiers != nil || found.Offer != nil {
		t.Errorf("lane row carries pool entitlement fields: tiers=%v offer=%v", found.Tiers, found.Offer)
	}
}

// A turn for a lane model reaches the lane — with no credential on the wire.
func TestLaneModelChatIsRoutedToTheLane(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	ts := newLaneServer(t, newLaneRegistry(t, laneMock))
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(laneModelID), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "pong") {
		t.Errorf("client body %q does not carry the lane's content", data)
	}
	if got := resp.Header.Get("X-Freelane-Served-Model"); got != laneModelUpstream {
		t.Errorf("served-model header = %q, want the lane's own upstream id %q", got, laneModelUpstream)
	}

	recorded := laneMock.Requests()
	if len(recorded) != 1 {
		t.Fatalf("mock lane saw %d requests, want 1", len(recorded))
	}
	if recorded[0].Authorization != "" {
		t.Errorf("the lane request carried Authorization %q; a keyless lane sends none", recorded[0].Authorization)
	}
	if !strings.Contains(recorded[0].Body, `"stream":true`) {
		t.Errorf("forwarded body %q is not streamed upstream; the surface relay drains an SSE body either way", recorded[0].Body)
	}
}

// The alias resolves to the same lane and the same upstream id — canonicalised
// before any prefix strip, or the short id would 404 on the wire.
func TestLaneAliasRoutesToTheSameUpstreamID(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	ts := newLaneServer(t, newLaneRegistry(t, laneMock))
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(laneModelAlias), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alias turn status = %d, want 200: %s", resp.StatusCode, data)
	}
	recorded := laneMock.Requests()
	if len(recorded) != 1 {
		t.Fatalf("mock lane saw %d requests, want 1", len(recorded))
	}
	if !strings.Contains(recorded[0].Body, laneModelUpstream) {
		t.Errorf("alias turn forwarded %q, want the lane's own upstream id %q", recorded[0].Body, laneModelUpstream)
	}
}

// TestUnmatchedModelIsRefused pins the lane-only routing contract: a model no
// lane owns is refused with the 404 model_not_found copy and never reaches
// any lane. (It rode the pool before the pooled transport was excised,
// docs/decisions/freebuff-removal.md.)
func TestUnmatchedModelIsRefused(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	ts := newLaneServer(t, newLaneRegistry(t, laneMock))
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(modelA), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "model_not_found") {
		t.Errorf("body %q does not carry the model_not_found code", data)
	}
	if len(laneMock.Requests()) != 0 {
		t.Errorf("a model no lane owns was routed to the lane (%d lane requests)", len(laneMock.Requests()))
	}
}

// A lane refusal reaches the client with the status that is actually true: a
// quota wall is a 429 carrying the lane's own backoff, not a dead model.
func TestLaneRefusalMapsToTheClientWire(t *testing.T) {
	cases := []struct {
		name       string
		upstream   int
		body       string
		wantStatus int
		wantCode   string
	}{
		{"quota wall", 429, `{"error":{"message":"rate limit exceeded"}}`, http.StatusTooManyRequests, "rate_limit_exceeded"},
		{"model verdict", 404, `{"error":{"code":"model_not_found"}}`, http.StatusBadRequest, "model_unavailable"},
		{"upstream failure", 503, `Service Unavailable`, http.StatusBadGateway, "lane_error"},
		{"credential demand", 401, `{"error":{"message":"no key"}}`, http.StatusBadGateway, "lane_credential_required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			laneMock := testmock.New()
			defer laneMock.Close()
			laneMock.ScriptRefusal("/chat/completions", tc.upstream,
				map[string]string{"Content-Type": "application/json"}, tc.body)

			ts := newLaneServer(t, newLaneRegistry(t, laneMock))
			resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(laneModelID), nil)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tc.wantStatus, data)
			}
			if !strings.Contains(string(data), tc.wantCode) {
				t.Errorf("body %q does not carry the code %q", data, tc.wantCode)
			}
		})
	}
}

// MODELS_ALLOW gates lanes too: an operator allowlist that exempted a whole
// transport would be a silent bypass.
func TestModelsAllowGatesLanes(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	mut := func(c *config.Config) {
		c.AdminToken = config.DefaultAdminToken
		c.ModelsAllow = []string{modelA}
	}
	srv, _ := server.NewTestServerStack(t, nil, nil, mut, nil, nil,
		server.WithLanes(newLaneRegistry(t, laneMock)))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	_, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if strings.Contains(string(data), laneModelID) {
		t.Errorf("/v1/models advertised a lane outside MODELS_ALLOW: %s", data)
	}
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", laneChatBody(laneModelID), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("allowlisted-off lane turn status = %d, want 400: %s", resp.StatusCode, body)
	}
	if len(laneMock.Requests()) != 0 {
		t.Error("a pruned lane model still reached the lane")
	}
}

// The single-model retrieve surface must know the lane too, or a listed id
// 404s on retrieve.
func TestLaneModelRetrieveResolves(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	ts := newLaneServer(t, newLaneRegistry(t, laneMock))

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models/"+laneModelID, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retrieve status = %d, want 200: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), laneModelID) {
		t.Errorf("retrieve body %q does not echo the requested id", data)
	}
}

// A non-streaming client is answered from a streamed lane turn, exactly as a
// pooled turn is.
func TestLaneNonStreamingClientGetsJSON(t *testing.T) {
	laneMock := testmock.New()
	defer laneMock.Close()
	laneMock.ScriptChatStream("/chat/completions", laneStreamFrames)

	ts := newLaneServer(t, newLaneRegistry(t, laneMock))
	body := []byte(`{"model":"` + laneModelID + `","messages":[{"role":"user","content":"ping"}],"stream":false}`)
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/chat/completions", body, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var answer struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		t.Fatalf("unmarshal answer %q: %v", data, err)
	}
	if answer.Object != "chat.completion" {
		t.Errorf("object = %q, want chat.completion", answer.Object)
	}
	if len(answer.Choices) == 0 || !strings.Contains(answer.Choices[0].Message.Content, "pong") {
		t.Errorf("accumulated answer %q does not carry the lane's content", data)
	}
	recorded := laneMock.Requests()
	if len(recorded) != 1 || !strings.Contains(recorded[0].Body, `"stream":true`) {
		t.Errorf("the lane was asked for %q; a non-streaming client is answered from a streamed lane turn", recorded[0].Body)
	}
}

// The built-in lane table is what a production boot installs: its rows must
// appear on /v1/models with the measured spec lock, and the ids must resolve
// through the same registry the dispatcher uses.
func TestModelsSurfaceListsBuiltinLaneRows(t *testing.T) {
	reg, err := lanes.Builtins()
	if err != nil {
		t.Fatalf("lanes.Builtins() = %v", err)
	}
	ts := newLaneServer(t, reg)

	first := lanes.Kilo().Models[0]
	wantID := lanes.Canonical("kilo", first.ID)
	resp, data := doJSON(t, http.MethodGet, ts.URL+"/v1/models", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var envelope modelsEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatalf("unmarshal /v1/models: %v", err)
	}
	for i := range envelope.Data {
		row := envelope.Data[i]
		if row.ID != wantID {
			continue
		}
		if row.Lane != "kilo" || row.OwnedBy != "kilo" || row.Status != "lane" {
			t.Errorf("builtin row ownership = lane %q owned_by %q status %q, want kilo/kilo/lane", row.Lane, row.OwnedBy, row.Status)
		}
		if row.ContextLen <= 0 || row.MaxOutput <= 0 {
			t.Errorf("builtin row spec lock = ctx %d out %d, want the measured positive numbers", row.ContextLen, row.MaxOutput)
		}
		return
	}
	t.Fatalf("/v1/models does not advertise the builtin lane model %q: %s", wantID, data)
}

// lanesCatalogEnvelope is the GET /admin/api/lanes wire shape, typed for the
// assertions below.
type lanesCatalogEnvelope struct {
	Lanes []struct {
		ID         string `json:"id"`
		BaseURL    string `json:"base_url"`
		DirectOnly bool   `json:"direct_only"`
		Models     []struct {
			ID                string   `json:"id"`
			UpstreamID        string   `json:"upstream_id"`
			Alias             string   `json:"alias"`
			ContextTokens     int      `json:"context_tokens"`
			MaxOutputTokens   int      `json:"max_output_tokens"`
			ReasoningEfforts  []string `json:"reasoning_efforts"`
			WireShapes        []string `json:"wire_shapes"`
			SupportsTools     bool     `json:"supports_tools"`
			SupportsStreaming bool     `json:"supports_streaming"`
		} `json:"models"`
	} `json:"lanes"`
}

// newLaneCatalogServer wires the real stack with a custom lane registry and
// the same "secret" admin token dashboardServer uses, so authedCookie works.
func newLaneCatalogServer(t *testing.T, reg *lanes.Registry, mut func(*config.Config)) *httptest.Server {
	t.Helper()
	m := func(c *config.Config) {
		c.AdminToken = "secret"
		if mut != nil {
			mut(c)
		}
	}
	srv, _ := server.NewTestServerStack(t, nil, nil, m, nil, nil, server.WithLanes(reg))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// TestAdminLanesCatalogSurface pins GET /admin/api/lanes: the admin catalog
// mirrors the /v1/models surface (canonical id, alias, spec lock, wire
// shapes) so the dashboard's lane views render from one honest source. An
// empty registry answers {"lanes":[]}, never null and never a fabricated row.
func TestAdminLanesCatalogSurface(t *testing.T) {
	mockLane := testmock.New()
	defer mockLane.Close()
	ts := newLaneCatalogServer(t, newLaneRegistry(t, mockLane), nil)
	cookie := authedCookie(t, ts)

	resp, data := doJSON(t, http.MethodGet, ts.URL+"/admin/api/lanes", nil, map[string]string{"Cookie": cookie})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, data)
	}
	var cat lanesCatalogEnvelope
	if err := json.Unmarshal(data, &cat); err != nil {
		t.Fatalf("unmarshal /admin/api/lanes: %v", err)
	}
	if len(cat.Lanes) != 1 {
		t.Fatalf("lanes = %d, want 1: %s", len(cat.Lanes), data)
	}
	lane := cat.Lanes[0]
	if lane.ID != "mocklane" || lane.BaseURL != mockLane.URL() || !lane.DirectOnly {
		t.Errorf("lane row = %+v, want mocklane at %s direct-only", lane, mockLane.URL())
	}
	if len(lane.Models) != 1 {
		t.Fatalf("models = %d, want 1: %s", len(lane.Models), data)
	}
	m := lane.Models[0]
	if m.ID != laneModelID || m.UpstreamID != laneModelUpstream || m.Alias != laneModelAlias {
		t.Errorf("model identity = %q / %q / %q, want %q / %q / %q", m.ID, m.UpstreamID, m.Alias, laneModelID, laneModelUpstream, laneModelAlias)
	}
	if m.ContextTokens != 128000 || m.MaxOutputTokens != 4096 || !m.SupportsTools || !m.SupportsStreaming {
		t.Errorf("model spec lock = %+v, want the registered 128k/4096 with tools+streaming", m)
	}
	if len(m.WireShapes) != 1 || m.WireShapes[0] != "chat" {
		t.Errorf("wire_shapes = %v, want [chat]", m.WireShapes)
	}

	// Empty registry: the honest empty state, encoded as [] not null.
	empty := newLaneCatalogServer(t, lanes.New(), nil)
	resp, data = doJSON(t, http.MethodGet, empty.URL+"/admin/api/lanes", nil, map[string]string{"Cookie": authedCookie(t, empty)})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty status = %d, want 200: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), `"lanes":[]`) {
		t.Errorf("empty catalog = %s, want {\"lanes\":[]}", data)
	}
}

// TestAdminLanesCatalogAppliesModelsAllow pins the allowlist rule the admin
// catalog shares with /v1/models: an alias-only grant still lists the model
// (the canonical row carries its alias), and a fully gated lane stays
// visible with an empty model list — a gated model id never leaks into the
// dashboard catalog.
func TestAdminLanesCatalogAppliesModelsAllow(t *testing.T) {
	build := func(t *testing.T, allow ...string) *httptest.Server {
		t.Helper()
		mockLane := testmock.New()
		t.Cleanup(mockLane.Close)
		return newLaneCatalogServer(t, newLaneRegistry(t, mockLane), func(c *config.Config) {
			c.ModelsAllow = allow
		})
	}

	// Alias-only grant: the canonical row is listed with its alias attached.
	ts := build(t, laneModelAlias)
	_, data := doJSON(t, http.MethodGet, ts.URL+"/admin/api/lanes", nil, map[string]string{"Cookie": authedCookie(t, ts)})
	if !strings.Contains(string(data), laneModelID) || !strings.Contains(string(data), laneModelAlias) {
		t.Errorf("alias-only grant must list the canonical row carrying its alias: %s", data)
	}

	// Fully gated lane: still listed, with zero model rows.
	ts = build(t, "some-other-id")
	_, data = doJSON(t, http.MethodGet, ts.URL+"/admin/api/lanes", nil, map[string]string{"Cookie": authedCookie(t, ts)})
	if !strings.Contains(string(data), `"id":"mocklane"`) || strings.Contains(string(data), laneModelID) {
		t.Errorf("gated lane = %s, want the lane listed with no model rows", data)
	}
}
