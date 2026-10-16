// Package gateway is the M0 skeleton of the rewrite's HTTP surface: the lane
// registry and the /v1/chat/completions relay. The full resolver (aliases,
// effort/context suffixes, shape routing), the convert pipeline and canon
// substitution land in later slices; this package is deliberately a subset
// that the ported conformance harness can already exercise.
package gateway

import (
	"errors"
	"strings"
)

// ModelDef is one model a lane serves: ID is the id the upstream expects on
// the wire (what the relay rewrites the client's model field to).
type ModelDef struct {
	ID        string
	Alias     string
	Streaming bool
	Reasoning bool
	Vision    bool
}

// Lane is one upstream: where it lives, which paths it answers, how it
// authenticates, and the models it carries.
type Lane struct {
	ID            string
	BaseURL       string
	ChatPath      string
	ResponsesPath string
	MessagesPath  string
	// Auth is the lane's credential mode ("" = keyless). M0 lanes are keyless
	// and the relay sends no Authorization header; the auth modes land with
	// the lane-config slice.
	Auth   string
	Models []ModelDef
}

// Registry is the lane table. Registration happens at boot (or in a test) and
// the dispatch path only reads, so no lock discipline is needed beyond the
// caller's.
//
// Every read tolerates a nil registry: an unconfigured server reads as "no
// lanes", which is the shipped state, not an error.
type Registry struct {
	order []string
	byID  map[string]Lane
}

// New returns an empty registry. An empty registry is valid and shippable:
// every lookup misses.
func New() *Registry {
	return &Registry{byID: map[string]Lane{}}
}

// Register validates and adds one lane, mirroring the old registry's
// uniqueness rule: it returns an error — never a partial registration — when
// the lane is malformed, duplicates a lane id, or claims an upstream id
// another lane already owns (two lanes legitimately share upstream models, so
// the second one must namespace them). Nothing is published before every
// model has passed.
func (r *Registry) Register(l Lane) error {
	if strings.TrimSpace(l.ID) == "" {
		return errors.New("lane has an empty id")
	}
	if _, exists := r.byID[l.ID]; exists {
		return errors.New("lane " + l.ID + " is already registered")
	}
	if len(l.Models) == 0 {
		return errors.New("lane " + l.ID + " registers no models")
	}
	seen := make(map[string]bool, len(l.Models))
	for _, m := range l.Models {
		if strings.TrimSpace(m.ID) == "" {
			return errors.New("lane " + l.ID + " has a model with an empty id")
		}
		if seen[m.ID] {
			return errors.New("lane " + l.ID + " declares model " + m.ID + " twice")
		}
		seen[m.ID] = true
	}
	for _, id := range r.order {
		for _, owned := range r.byID[id].Models {
			if seen[owned.ID] {
				return errors.New("model " + owned.ID + " is already owned by lane " + id +
					"; lanes share upstream ids, so a client must namespace them (" + l.ID + "/" + owned.ID + ")")
			}
		}
	}
	r.byID[l.ID] = l
	r.order = append(r.order, l.ID)
	return nil
}

// ResolveModel resolves a client-sent model id to its lane and model: a
// def.ID matched exactly, or the namespaced `laneID + "/" + def.ID` form —
// both return def.ID as the upstream model. An exact match wins over the
// namespaced cut because a lane may itself declare an id that carries a
// slash. Aliases, effort/context suffixes and shape routing arrive with the
// full resolver in a later slice.
func (r *Registry) ResolveModel(id string) (Lane, ModelDef, bool) {
	id = strings.TrimSpace(id)
	if id == "" || r == nil {
		return Lane{}, ModelDef{}, false
	}
	for _, laneID := range r.order {
		lane := r.byID[laneID]
		for _, m := range lane.Models {
			if m.ID == id {
				return lane, m, true
			}
		}
	}
	if laneID, rest, ok := strings.Cut(id, "/"); ok {
		if lane, found := r.byID[laneID]; found {
			for _, m := range lane.Models {
				if m.ID == rest {
					return lane, m, true
				}
			}
		}
	}
	return Lane{}, ModelDef{}, false
}

// Models returns every lane model in lane registration order and then in each
// lane's declared model order.
func (r *Registry) Models() []ModelDef {
	if r == nil {
		return nil
	}
	var out []ModelDef
	for _, laneID := range r.order {
		out = append(out, r.byID[laneID].Models...)
	}
	return out
}
