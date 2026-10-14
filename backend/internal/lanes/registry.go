package lanes

import (
	"strings"
)

// Entry is one lane model as the rest of the gateway sees it: the lane that
// owns it plus the model definition plus the canonical namespaced id a client
// sends.
type Entry struct {
	Lane  Lane
	Model ModelDef
	// ID is the canonical `<lane>/<upstream-id>` a client sends.
	ID string
	// Alias is the model's short id ("" when the lane exposes none).
	Alias string
}

// owner binds a registered model id or alias to the lane that owns it.
type owner struct {
	laneID string
	model  ModelDef
}

// Registry is the lane table. Registration happens at boot (or in a test) and
// the dispatch path only ever reads, so no lock discipline is needed beyond
// the caller's.
//
// Every read tolerates a nil registry: an unconfigured server reads as "no
// lanes", which is the shipped state, not an error.
type Registry struct {
	order []string
	byID  map[string]Lane
	alias map[string]owner
	bare  map[string]owner
}

// New returns an empty registry. An empty registry is valid and shippable:
// every lookup misses and the gateway behaves exactly as it did before lanes
// existed.
func New() *Registry {
	return &Registry{
		byID:  map[string]Lane{},
		alias: map[string]owner{},
		bare:  map[string]owner{},
	}
}

// Default is the shipped registry: no lanes. An iteration that registers a
// lane builds its own registry and hands it to the server via WithLanes.
func Default() *Registry { return New() }

// Register validates and adds one lane. It returns an error — never a partial
// registration — when the lane is malformed, duplicates an existing lane id,
// introduces an id the gateway's model resolver would rewrite before a lane
// lookup could see it, or claims a bare upstream id another lane already owns.
func (r *Registry) Register(l Lane) error {
	canon, err := l.canonicalFor()
	if err != nil {
		return err
	}
	if _, exists := r.byID[canon.ID]; exists {
		return errField("lane " + canon.ID + " is already registered")
	}
	if len(canon.Models) == 0 {
		return errField("lane " + canon.ID + " registers no models")
	}
	if _, ok := canon.ShapePath(ShapeChat); !ok {
		return errField("lane " + canon.ID + " must declare a chat path")
	}
	for _, m := range canon.Models {
		if err := validateModel(canon.ID, m); err != nil {
			return err
		}
		if m.Alias == "" {
			continue
		}
		if o, dup := r.alias[m.Alias]; dup {
			return errField("alias " + m.Alias + " is already owned by lane " + o.laneID)
		}
	}
	for _, m := range canon.Models {
		if o, dup := r.bare[m.ID]; dup && o.laneID != canon.ID {
			return errField("model " + m.ID + " is already owned by lane " + o.laneID +
				"; lanes share upstream ids, so a client must namespace them (" +
				Canonical(canon.ID, m.ID) + ")")
		}
	}
	// Nothing is published before every model passed: a half-registered lane
	// would advertise ids whose upstream half answers.
	for _, m := range canon.Models {
		r.bare[m.ID] = owner{laneID: canon.ID, model: m}
		if m.Alias != "" {
			r.alias[m.Alias] = owner{laneID: canon.ID, model: m}
		}
	}
	r.byID[canon.ID] = canon
	r.order = append(r.order, canon.ID)
	return nil
}

// All returns the registered lanes in registration order.
func (r *Registry) All() []Lane {
	if r == nil {
		return nil
	}
	out := make([]Lane, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id])
	}
	return out
}

// Len reports how many lanes are registered.
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	return len(r.order)
}

// Lane returns the lane registered under id.
func (r *Registry) Lane(id string) (Lane, bool) {
	if r == nil {
		return Lane{}, false
	}
	l, ok := r.byID[strings.TrimSpace(id)]
	return l, ok
}

// Models returns every lane model as an Entry, in lane registration order and
// then in each lane's declared model order. This is what /v1/models renders.
func (r *Registry) Models() []Entry {
	var out []Entry
	for _, lane := range r.All() {
		for _, m := range lane.Models {
			out = append(out, Entry{
				Lane:  lane,
				Model: m,
				ID:    Canonical(lane.ID, m.ID),
				Alias: m.Alias,
			})
		}
	}
	return out
}

// Ids returns every id a client may send: the namespaced canonical id and the
// short alias, per model, in declaration order.
func (r *Registry) Ids() []string {
	var out []string
	for _, e := range r.Models() {
		out = append(out, e.ID)
		if e.Alias != "" {
			out = append(out, e.Alias)
		}
	}
	return out
}

// Canonical is the namespaced id a client sends for a lane model:
// `<lane>/<upstream-id>`. Lane-prefixed ids are what the ADR calls canonical,
// because two lanes may legitimately carry the same upstream model.
func Canonical(laneID, modelID string) string { return laneID + "/" + modelID }

// LaneOf resolves a client-sent model id to its lane and model, by strict
// precedence:
//
//  1. the alias map — canonicalised FIRST, never after a prefix strip. The
//     reverse order forwards an alias verbatim and 404s every short alias
//     while the whole suite stays green (runbook anti-pattern #8);
//  2. a `<lane>/<upstream-id>` namespace;
//  3. a bare upstream id — reachable only because Register refuses to let two
//     lanes own the same one, so this branch can never be ambiguous.
//
// A miss returns ok=false and the caller falls through to the pool path.
func (r *Registry) LaneOf(modelID string) (Lane, ModelDef, bool) {
	id := strings.TrimSpace(modelID)
	if id == "" || r == nil {
		return Lane{}, ModelDef{}, false
	}
	if o, ok := r.alias[id]; ok {
		return r.laneModel(o)
	}
	if laneID, rest, ok := strings.Cut(id, "/"); ok {
		if o, ok := r.bare[rest]; ok && o.laneID == laneID {
			return r.laneModel(o)
		}
	}
	if o, ok := r.bare[id]; ok {
		return r.laneModel(o)
	}
	return Lane{}, ModelDef{}, false
}

func (r *Registry) laneModel(o owner) (Lane, ModelDef, bool) {
	lane, ok := r.byID[o.laneID]
	if !ok {
		return Lane{}, ModelDef{}, false
	}
	for _, m := range lane.Models {
		if m.ID == o.model.ID {
			return lane, m, true
		}
	}
	return Lane{}, ModelDef{}, false
}

// validateModel rejects a model the gateway could never route to a lane: an
// empty id, an id the gateway's own resolver rewrites before the lane lookup
// runs, or a model that answers no wire shape at all.
func validateModel(laneID string, m ModelDef) error {
	if strings.TrimSpace(m.ID) == "" {
		return errField("lane " + laneID + " has a model with an empty id")
	}
	if bad := strippedSuffix(m.ID); bad != "" {
		return errField("lane " + laneID + " model " + m.ID + " ends in " + bad +
			", which the gateway's model resolver strips before a lane lookup (" +
			"backend/internal/registry/registry_resolve.go)")
	}
	if m.Alias != "" {
		if strings.ContainsAny(m.Alias, "/ ") {
			return errField("lane " + laneID + " alias " + m.Alias + " (no '/' or space)")
		}
		if bad := strippedSuffix(m.Alias); bad != "" {
			return errField("lane " + laneID + " alias " + m.Alias + " ends in " + bad +
				", which the gateway's model resolver strips before a lane lookup")
		}
	}
	if len(m.Shapes) == 0 {
		return errField("lane " + laneID + " model " + m.ID + " declares no wire shape")
	}
	seen := make(map[Shape]bool, len(m.Shapes))
	for _, sh := range m.Shapes {
		switch sh {
		case ShapeChat, ShapeResponses, ShapeMessages:
		default:
			return errField("lane " + laneID + " model " + m.ID + " declares unknown shape " + string(sh))
		}
		if seen[sh] {
			return errField("lane " + laneID + " model " + m.ID + " repeats shape " + string(sh))
		}
		seen[sh] = true
	}
	if m.ContextTokens < 0 || m.MaxOutputTokens < 0 {
		return errField("lane " + laneID + " model " + m.ID + " has a negative spec-lock number")
	}
	return nil
}

// resolvableTags mirrors the tag set registry.ResolveModel strips from a
// model id (registry_resolve.go:20-34). A lane model id carrying one of these
// is unreachable: the client sends it, the gateway rewrites it, and the lane
// lookup never sees what was sent.
var resolvableTags = map[string]bool{
	"max": true, "high": true, "medium": true, "low": true,
	"minimal": true, "xhigh": true, "ultra": true,
}

// strippedSuffix returns the trailing "(tag)", ":tag" or "[tag]" the gateway's
// model resolver rewrites away, or "" when id survives resolution intact.
func strippedSuffix(id string) string {
	if i := strings.LastIndex(id, ":"); i > 0 && resolvableTags[normalizeTag(id[i+1:])] {
		return id[i:]
	}
	if i := strings.LastIndex(id, "("); i > 0 && strings.HasSuffix(id, ")") &&
		resolvableTags[normalizeTag(id[i+1:len(id)-1])] {
		return id[i:]
	}
	if i := strings.LastIndex(id, "["); i > 0 && strings.HasSuffix(id, "]") {
		switch normalizeTag(id[i+1 : len(id)-1]) {
		case "1m", "200k":
			return id[i:]
		}
	}
	return ""
}

func normalizeTag(tag string) string { return strings.ToLower(strings.TrimSpace(tag)) }
