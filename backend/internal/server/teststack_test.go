package server

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"freelane/backend/internal/config"
	"freelane/backend/internal/lanes"
	"freelane/backend/internal/logring"
	"freelane/backend/internal/testutil"
)

// harnessLaneModels is the model catalog the shared harness lanes serve.
//
// The test corpus sends a wide set of ids; the harness registers a superset
// so a test asserts on the surface it means to test, never on lane routing.
// Every fact here is deliberately permissive: these are wire-shape tests, and
// a spec-lock fact belongs to the lane tables the real probes measured.
func harnessLaneModels() []lanes.ModelDef {
	ids := []string{
		"deepseek/deepseek-v4-flash",
		"deepseek/deepseek-v4-pro",
		"openai/gpt-6-luna",
		"openai/gpt-6.1-sol",
		"openai/gpt-5.6-luna",
		"mimo/mimo-v2.5",
		"mimo/mimo-v2.6-pro",
		"minimax/minimax-m3",
		"z-ai/glm-5.2",
		"z-ai/glm-5.3-flash",
		"upstage/solar-pro4",
		"upstage/solar-mini4",
		"stealth/ox-alpha",
		"stealth/space-bunny-alpha",
		"meta/muse-spark-1.3-contributor",
		"meta/muse-spark-1.2-contributor",
		"google/gemini-3.8-flash",
		"anthropic/claude-fable-5.1",
		"anthropic/claude-sonnet-4",
		"anthropic/claude-3-opus",
		"anthropic/claude-opus-4-6",
	}
	defs := make([]lanes.ModelDef, 0, len(ids))
	for _, id := range ids {
		defs = append(defs, lanes.ModelDef{
			ID:              id,
			ContextTokens:   200000,
			MaxOutputTokens: 32000,
			Efforts:         []string{"low", "medium", "high", "xhigh", "max"},
			Shapes:          []lanes.Shape{lanes.ShapeChat, lanes.ShapeResponses, lanes.ShapeMessages},
			Tools:           true,
			Streaming:       true,
			Reasoning:       true,
			Vision:          true,
		})
	}
	return defs
}

// harnessLaneRegistry builds the lane table for the harness: one lane per
// mock lane server. The FIRST lane owns the bare ids the tests send; any
// additional lane gets namespaced ids so the registry's uniqueness rule holds
// (a bare upstream id may belong to only one lane).
func harnessLaneRegistry(t *testing.T, mocks []*testutil.MockLane) *lanes.Registry {
	t.Helper()
	reg := lanes.New()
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
		lane := lanes.Lane{
			ID:            laneID,
			BaseURL:       mock.URL(),
			ChatPath:      "/chat/completions",
			ResponsesPath: "/responses",
			MessagesPath:  "/messages",
			Auth:          lanes.AuthNone,
			ProbeEvery:    time.Hour,
			Models:        defs,
		}
		if err := reg.Register(lane); err != nil {
			t.Fatalf("harness lane registration: %v", err)
		}
	}
	return reg
}

// NewTestServerStack is the exported helper for the external test package's
// thin httptest wrappers
func NewTestServerStack(t *testing.T, apiKeys []string, mocks []*testutil.MockLane, mut func(*config.Config), logger *slog.Logger, ring *logring.Handler, opts ...func(*Server)) (*Server, *lanes.Registry) {
	return newTestServerStack(t, apiKeys, mocks, mut, logger, ring, opts...)
}

// newTestServerStack is the ONE internal stack constructor: a lane registry
// over the mock lane servers plus the server under test. The pooled
// clients/sessions/pool of the pre-removal stack died with the vendor
// (docs/decisions/freebuff-removal.md).
func newTestServerStack(t *testing.T, apiKeys []string, mocks []*testutil.MockLane, mut func(*config.Config), logger *slog.Logger, ring *logring.Handler, opts ...func(*Server)) (*Server, *lanes.Registry) {
	t.Helper()
	cfg := &config.Config{
		APIKeys:          apiKeys,
		LogAccess:        true,
		DashboardEnabled: true,
		// Dev tools default off in production (DEVTOOLS_ENABLED); the test
		// stack exercises the smoke/playground surfaces, so keep them on
		// unless a test explicitly flips it (S-05 gate tests set false).
		DevToolsEnabled: true,
	}
	if mut != nil {
		mut(cfg)
	}
	reg := harnessLaneRegistry(t, mocks)
	// Options are applied inside New, BEFORE the dashboard construction, so
	// version/auth-client wiring reaches the embedded SPA.
	serverOpts := []Option{WithLanes(reg)}
	for _, o := range opts {
		serverOpts = append(serverOpts, o)
	}
	srv := New(cfg, logger, ring, "", serverOpts...)
	return srv, reg
}
