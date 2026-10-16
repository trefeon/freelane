// Ported from the dsh-our-free-model channel pack (MIT © 2026 Jet, gitee.com/iJetLi/deepseek-harness-codearts) — vendored in dsh-our-free-model.
//
// Store is the state document's persistence: one JSON file, read once at open
// and written atomically (tmp + rename) after every accepted update. The
// in-memory copy is authoritative once loaded — the reference's AccountPool
// learned the hard way that reading back a lagging snapshot loses concurrent
// rate-limit marks (account-pool.ts:98-107) and had to serialize its writes
// (account-pool.ts:250-265) — and a mutex does the same here, so two writers
// can never interleave read-modify-write.

package channels

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// EnvStateDir overrides the state directory outright (tests use it to
	// isolate from the real home).
	EnvStateDir = "FREELANE_CHANNELS_DIR"
	// EnvHome is the freelane home whose channels/ subdirectory holds the
	// state document when EnvStateDir is unset.
	EnvHome = "FREELANE_HOME"
	// stateFileName is the document name inside the state directory.
	stateFileName = "state.json"
)

// DefaultStateDir resolves where the state document lives, in the reference's
// priority order (resolveChannelPackHome, channel-pack-store.ts:545-553) with
// freelane names: FREELANE_CHANNELS_DIR → FREELANE_HOME/channels →
// ~/.freelane/channels.
func DefaultStateDir() string {
	if dir := strings.TrimSpace(os.Getenv(EnvStateDir)); dir != "" {
		return dir
	}
	if home := strings.TrimSpace(os.Getenv(EnvHome)); home != "" {
		return filepath.Join(home, "channels")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, ".freelane", "channels")
}

// Store owns one state document. Open it with OpenStore: a zero Store reads as
// empty state but cannot write. All methods are safe for concurrent use.
type Store struct {
	mu    sync.Mutex
	path  string
	state State
}

// OpenStore opens (creating the directory 0700 when needed) the state document
// under dir. An empty dir resolves through DefaultStateDir. A missing document
// opens as empty state; an unreadable or syntactically corrupt one is an
// error, so a damaged account index is never silently overwritten by the next
// write (the reference warned and started empty, but it had a logger; there is
// one honest failure mode here instead of a quiet one).
func OpenStore(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultStateDir()
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("channels: create state dir %s: %w", dir, err)
	}
	s := &Store{path: filepath.Join(dir, stateFileName)}
	blob, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("channels: read %s: %w", s.path, err)
	}
	st, err := decodeState(blob)
	if err != nil {
		return nil, fmt.Errorf("channels: parse %s: %w", s.path, err)
	}
	s.state = st
	return s, nil
}

// State returns a deep copy of the current state: mutating the result — nested
// maps included — never reaches the store. A Store that has not been opened
// (or a zero Store) reads as empty state.
func (s *Store) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneState(s.state)
}

// Update applies fn to a copy of the state and persists it atomically: when fn
// returns an error nothing is written and the state is unchanged; when the
// write itself fails, the previous state stays authoritative in memory. fn
// must not retain the pointer it is given. A successful fn that changed
// nothing still rewrites the document — the caller composes the decision
// (e.g. SetModelRateLimit's return value) inside fn.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if err := fn(&next); err != nil {
		return err
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.state = next
	return nil
}

// write persists state via a same-directory temp file, then renames over the
// live document — the reference's atomic-write recipe
// (channel-pack-store.ts:477-481), with the permissions the port brief adds:
// the document is 0600 and a freshly created directory 0700. A failure
// removes the temp file so no partial document is ever visible.
func (s *Store) write(st State) error {
	blob, err := encodeState(st)
	if err != nil {
		return fmt.Errorf("channels: encode state: %w", err)
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("channels: create %s: %w", tmp, err)
	}
	if _, err := f.Write(blob); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("channels: write %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("channels: sync %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("channels: close %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("channels: replace %s: %w", s.path, err)
	}
	return nil
}

// cloneState deep-copies a state and normalizes nil containers to empty ones,
// so in-memory state, the encoded document and a reload compare equal.
func cloneState(st State) State {
	out := State{
		Accounts:       make([]Account, len(st.Accounts)),
		DisabledModels: make(map[string]map[string]bool, len(st.DisabledModels)),
		ProviderOrder:  append([]string{}, st.ProviderOrder...),
	}
	for i, a := range st.Accounts {
		a.ModelRateLimits = maps.Clone(a.ModelRateLimits)
		out.Accounts[i] = a
	}
	for provider, models := range st.DisabledModels {
		out.DisabledModels[provider] = maps.Clone(models)
	}
	if out.ProviderOrder == nil {
		out.ProviderOrder = []string{}
	}
	return out
}

// stateDoc is the on-disk document. Unknown keys from other writers are
// ignored on load and absent from the next write: the reference store was a
// whole-document replace and so is this one.
type stateDoc struct {
	Accounts       []Account                  `json:"accounts"`
	DisabledModels map[string]map[string]bool `json:"disabledModels"`
	ProviderOrder  []string                   `json:"providerOrder"`
}

// encodeState renders the document, normalizing dirt on the way out: nil
// containers become empty ones, only explicit-true blacklist entries survive,
// and empty provider maps disappear (sanitizeDisabledModels,
// channel-pack-store.ts:213-231).
func encodeState(st State) ([]byte, error) {
	doc := stateDoc{
		Accounts:       st.Accounts,
		DisabledModels: map[string]map[string]bool{},
		ProviderOrder:  st.ProviderOrder,
	}
	if doc.Accounts == nil {
		doc.Accounts = []Account{}
	}
	if doc.ProviderOrder == nil {
		doc.ProviderOrder = []string{}
	}
	for provider, models := range st.DisabledModels {
		if provider == "" {
			continue
		}
		per := make(map[string]bool, len(models))
		for modelID, closed := range models {
			if modelID != "" && closed {
				per[modelID] = true
			}
		}
		if len(per) > 0 {
			doc.DisabledModels[provider] = per
		}
	}
	return json.MarshalIndent(doc, "", "  ")
}

// decodeState reads the document field-by-field, tolerantly per field (dirty
// rows/values are dropped as the reference sanitizers did) but strictly about
// the document itself: a top-level value that is not a JSON object fails.
func decodeState(blob []byte) (State, error) {
	var doc struct {
		Accounts       json.RawMessage `json:"accounts"`
		DisabledModels json.RawMessage `json:"disabledModels"`
		ProviderOrder  json.RawMessage `json:"providerOrder"`
	}
	if err := json.Unmarshal(blob, &doc); err != nil {
		return State{}, err
	}
	var accounts []Account
	if err := json.Unmarshal(doc.Accounts, &accounts); err != nil {
		accounts = nil // missing or non-array accounts reads as empty
	}
	return State{
		Accounts:       SanitizeAccounts(accounts),
		DisabledModels: decodeDisabledModels(doc.DisabledModels),
		ProviderOrder:  decodeProviderOrder(doc.ProviderOrder),
	}, nil
}

// decodeDisabledModels keeps only provider → model → literal-true entries and
// drops empty provider maps (sanitizeDisabledModels,
// channel-pack-store.ts:213-231).
func decodeDisabledModels(raw json.RawMessage) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	var providers map[string]json.RawMessage
	if json.Unmarshal(raw, &providers) != nil {
		return out
	}
	for provider, value := range providers {
		if provider == "" {
			continue
		}
		var models map[string]json.RawMessage
		if json.Unmarshal(value, &models) != nil {
			continue
		}
		per := map[string]bool{}
		for modelID, flag := range models {
			if modelID != "" && string(flag) == "true" {
				per[modelID] = true
			}
		}
		if len(per) > 0 {
			out[provider] = per
		}
	}
	return out
}

// decodeProviderOrder keeps non-empty string ids, deduplicating while keeping
// first-occurrence order; no membership check against known providers, because
// that set changes with every channel port (sanitizeProviderOrder,
// channel-pack-store.ts:156-170).
func decodeProviderOrder(raw json.RawMessage) []string {
	out := []string{}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return out
	}
	seen := map[string]bool{}
	for _, item := range items {
		var id string
		if json.Unmarshal(item, &id) != nil || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
