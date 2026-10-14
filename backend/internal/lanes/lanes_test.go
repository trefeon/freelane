package lanes

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// testLane is a well-formed lane used as the base for the rejection cases.
func testLane(id string, models ...ModelDef) Lane {
	return Lane{
		ID:         id,
		BaseURL:    "https://example.invalid/v1",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		ProbeEvery: 15 * time.Minute,
		Models:     models,
	}
}

func testModel(id, alias string) ModelDef {
	return ModelDef{ID: id, Alias: alias, Shapes: []Shape{ShapeChat}}
}

// The shipped state: an empty registry resolves nothing and renders nothing.
// It is a complete state, not a gap.
func TestEmptyRegistryIsShippable(t *testing.T) {
	for name, r := range map[string]*Registry{"new": New(), "default": Default()} {
		if r.Len() != 0 || len(r.Models()) != 0 || len(r.Ids()) != 0 {
			t.Errorf("%s registry is not empty: len=%d models=%d ids=%d", name, r.Len(), len(r.Models()), len(r.Ids()))
		}
		if _, _, ok := r.LaneOf("kilo/anything"); ok {
			t.Errorf("%s registry resolved a lane", name)
		}
	}
}

// A nil registry reads as the shipped state rather than panicking, so a
// Server built without WithLanes is safe on every read path.
func TestNilRegistryReadsEmpty(t *testing.T) {
	var r *Registry
	if r.Len() != 0 || len(r.Models()) != 0 || len(r.Ids()) != 0 || len(r.All()) != 0 {
		t.Error("nil registry did not read as empty")
	}
	if _, _, ok := r.LaneOf("anything"); ok {
		t.Error("nil registry resolved a lane")
	}
	if _, ok := r.Lane("kilo"); ok {
		t.Error("nil registry returned a lane")
	}
}

func TestLaneOfPrecedence(t *testing.T) {
	r := New()
	if err := r.Register(testLane("kilo", testModel("z-ai/glm:free", "kilo-glm"))); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"alias resolves to the lane's own upstream id", "kilo-glm", true},
		{"namespaced id resolves", "kilo/z-ai/glm:free", true},
		{"bare upstream id resolves", "z-ai/glm:free", true},
		{"wrong lane prefix does not resolve", "ovh/z-ai/glm:free", false},
		{"unknown id does not resolve", "kilo/nope", false},
		{"empty does not resolve", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lane, model, ok := r.LaneOf(tc.input)
			if ok != tc.want {
				t.Fatalf("LaneOf(%q) ok = %v, want %v", tc.input, ok, tc.want)
			}
			if ok && (lane.ID != "kilo" || model.ID != "z-ai/glm:free") {
				t.Fatalf("LaneOf(%q) = lane %q model %q, want kilo/z-ai/glm:free", tc.input, lane.ID, model.ID)
			}
		})
	}
}

// The alias must be canonicalised BEFORE any prefix strip: stripping first
// forwards the short id verbatim and 404s it while the suite stays green
// (runbook anti-pattern #8).
func TestAliasCanonicalisesBeforePrefixStrip(t *testing.T) {
	r := New()
	// The alias itself contains a slash, so a naive "split on /" lookup would
	// treat "kilo" as the lane and "glm" as the model and miss entirely.
	if err := r.Register(Lane{
		ID:         "kilo",
		BaseURL:    "https://example.invalid",
		ChatPath:   "/chat/completions",
		Auth:       AuthNone,
		ProbeEvery: 15 * time.Minute,
		Models: []ModelDef{
			{ID: "z-ai/glm:free", Alias: "glm", Shapes: []Shape{ShapeChat}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	lane, model, ok := r.LaneOf("glm")
	if !ok || lane.ID != "kilo" || model.ID != "z-ai/glm:free" {
		t.Fatalf("LaneOf(alias) = (%q, %q, %v), want (kilo, z-ai/glm:free, true)", lane.ID, model.ID, ok)
	}
}

// Two lanes may carry the same upstream model, but then only the namespaced
// id is unambiguous — and Register refuses the collision outright rather than
// letting registration order decide.
func TestBareIdOwnedByTwoLanesIsRejected(t *testing.T) {
	r := New()
	if err := r.Register(testLane("kilo", testModel("gpt-oss-120b", "kilo-oss"))); err != nil {
		t.Fatal(err)
	}
	err := r.Register(testLane("ovh", testModel("gpt-oss-120b", "ovh-oss")))
	if err == nil || !strings.Contains(err.Error(), "already owned by lane kilo") {
		t.Fatalf("second registration of a shared bare id = %v, want an explicit ownership refusal", err)
	}
	if r.Len() != 1 {
		t.Fatalf("registry length = %d after a rejected registration, want 1 (no partial publish)", r.Len())
	}
}

func TestRegisterRejections(t *testing.T) {
	cases := []struct {
		name string
		lane Lane
		want string
	}{
		{
			name: "lane id must be present",
			lane: Lane{BaseURL: "https://e.invalid", ChatPath: "/c", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "lane id is empty",
		},
		{
			name: "lane id must not carry a namespace separator",
			lane: Lane{ID: "a/b", BaseURL: "https://e.invalid", ChatPath: "/c", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "lane id a/b",
		},
		{
			name: "a lane that needs a credential is not a lane",
			lane: Lane{ID: "k", BaseURL: "https://e.invalid", ChatPath: "/c", Auth: AuthMode("bearer"), ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "a keyless lane must be none",
		},
		{
			name: "plain http is loopback only",
			lane: Lane{ID: "k", BaseURL: "http://example.invalid", ChatPath: "/c", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "http is loopback-only",
		},
		{
			name: "plain http to a bare hostname is never loopback",
			lane: Lane{ID: "k", BaseURL: "http://localhost:1234", ChatPath: "/c", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "http is loopback-only",
		},
		{
			name: "probe cadence must be positive",
			lane: Lane{ID: "k", BaseURL: "https://e.invalid", ChatPath: "/c", Auth: AuthNone, Models: []ModelDef{testModel("m", "")}},
			want: "probe cadence must be positive",
		},
		{
			name: "paths must be rooted",
			lane: Lane{ID: "k", BaseURL: "https://e.invalid", ChatPath: "chat/completions", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{testModel("m", "")}},
			want: "must start with '/'",
		},
		{
			name: "a lane must answer chat",
			lane: Lane{ID: "k", BaseURL: "https://e.invalid", ResponsesPath: "/responses", Auth: AuthNone, ProbeEvery: time.Minute, Models: []ModelDef{{ID: "m", Shapes: []Shape{ShapeResponses}}}},
			want: "must declare a chat path",
		},
		{
			name: "a lane must register a model",
			lane: Lane{ID: "k", BaseURL: "https://e.invalid", ChatPath: "/c", Auth: AuthNone, ProbeEvery: time.Minute},
			want: "registers no models",
		},
		{
			name: "a model must answer a shape",
			lane: testLane("k", ModelDef{ID: "m"}),
			want: "declares no wire shape",
		},
		{
			name: "an unknown shape is a typo, not a capability",
			lane: testLane("k", ModelDef{ID: "m", Shapes: []Shape{"batch"}}),
			want: "unknown shape batch",
		},
		{
			name: "the resolver rewrites an effort-suffixed id before the lane lookup",
			lane: testLane("k", testModel("vendor/model:high", "")),
			want: ":high",
		},
		{
			name: "the resolver rewrites a context-marker id too",
			lane: testLane("k", testModel("vendor/model[1m]", "")),
			want: "[1m]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New()
			err := r.Register(tc.lane)
			if err == nil {
				t.Fatalf("Register accepted an invalid lane; want an error naming %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Register error = %q, want it to name %q", err, tc.want)
			}
			if r.Len() != 0 {
				t.Fatalf("registry length = %d after a rejected registration, want 0", r.Len())
			}
		})
	}
}

// A lane id the resolver leaves intact is legal even though it looks like a
// suffix, because the suffix is not one of the stripped tags.
func TestFreeSuffixIsNotStripped(t *testing.T) {
	r := New()
	if err := r.Register(testLane("k", testModel("z-ai/glm-4.6:free", "kilo-glm"))); err != nil {
		t.Fatalf("Register rejected a :free id: %v", err)
	}
	if _, _, ok := r.LaneOf("k/z-ai/glm-4.6:free"); !ok {
		t.Fatal("a :free lane id must resolve")
	}
}

func TestRegisterRejectsDuplicateAlias(t *testing.T) {
	r := New()
	if err := r.Register(testLane("kilo", testModel("a:free", "glm"))); err != nil {
		t.Fatal(err)
	}
	err := r.Register(testLane("ovh", testModel("b:free", "glm")))
	if err == nil || !strings.Contains(err.Error(), "already owned by lane kilo") {
		t.Fatalf("duplicate alias error = %v, want an ownership refusal", err)
	}
}

func TestRegisterRejectsDuplicateLaneID(t *testing.T) {
	r := New()
	lane := testLane("kilo", testModel("a:free", ""))
	if err := r.Register(lane); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(lane); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("duplicate lane id error = %v, want an explicit refusal", err)
	}
}

// Registration errors are a typed vocabulary, so a caller can assert on them
// without string matching the whole message.
func TestRegisterErrorsAreTheLaneVocabulary(t *testing.T) {
	var errFieldType errField
	if err := New().Register(Lane{}); !errors.As(err, &errFieldType) {
		t.Fatalf("Register error = %T, want errField", err)
	}
}

func TestModelsAndIdsCarryTheNamespace(t *testing.T) {
	r := New()
	if err := r.Register(Lane{
		ID:            "kilo",
		BaseURL:       "https://example.invalid",
		ChatPath:      "/chat/completions",
		ResponsesPath: "/responses",
		Auth:          AuthNone,
		ProbeEvery:    10 * time.Minute,
		DirectOnly:    true,
		Models: []ModelDef{
			{ID: "z-ai/glm:free", Alias: "kilo-glm", Shapes: []Shape{ShapeChat, ShapeResponses}, ContextTokens: 128000, MaxOutputTokens: 4096, Tools: true, Streaming: true},
			{ID: "x:free", Shapes: []Shape{ShapeChat}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	entries := r.Models()
	if len(entries) != 2 {
		t.Fatalf("Models() length = %d, want 2", len(entries))
	}
	if entries[0].ID != "kilo/z-ai/glm:free" || entries[0].Alias != "kilo-glm" {
		t.Errorf("entry 0 = %+v, want the namespaced id and the alias", entries[0])
	}
	if !entries[0].Lane.DirectOnly || entries[0].Lane.ProbeEvery != 10*time.Minute {
		t.Errorf("entry 0 lane facts lost: direct_only=%v probe=%v", entries[0].Lane.DirectOnly, entries[0].Lane.ProbeEvery)
	}
	want := []string{"kilo/z-ai/glm:free", "kilo-glm", "kilo/x:free"}
	got := r.Ids()
	if len(got) != len(want) {
		t.Fatalf("Ids() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Ids() = %v, want %v", got, want)
		}
	}
}

func TestShapePathReportsUndeclaredShapes(t *testing.T) {
	if _, ok := New().Lane("nope"); ok {
		t.Fatal("empty registry returned a lane")
	}
	l := Lane{ChatPath: "/c"}
	if p, ok := l.ShapePath(ShapeChat); !ok || p != "/c" {
		t.Errorf("ShapePath(chat) = (%q, %v), want (/c, true)", p, ok)
	}
	if _, ok := l.ShapePath(ShapeResponses); ok {
		t.Error("ShapePath(responses) reported a path the lane does not declare")
	}
	if _, ok := l.ShapePath("batch"); ok {
		t.Error("ShapePath(batch) reported a path for an unknown shape")
	}
}
