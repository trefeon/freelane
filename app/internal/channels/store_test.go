package channels_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"freelane/app/internal/channels"
	"freelane/app/internal/testutil"
)

// stateFilePath names the document inside a store directory; the tests reach
// for it directly because the store's own surface deliberately has no path
// getter.
func stateFilePath(dir string) string { return filepath.Join(dir, "state.json") }

func addAccount(st *channels.State, id string) {
	st.Accounts = append(st.Accounts, channels.Account{
		ID: id, Provider: "p", Nickname: id, Enabled: true,
		CredentialRef: "P_ACCOUNT_" + strings.ToUpper(id), CreatedAt: 111, Refreshable: true,
	})
}

// TestStoreRoundTrip writes through Update, reads back in-process and from a
// freshly opened store.
func TestStoreRoundTrip(t *testing.T) {
	dir := testutil.TempDir(t)
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if st := s.State(); len(st.Accounts) != 0 || len(st.DisabledModels) != 0 || len(st.ProviderOrder) != 0 {
		t.Fatalf("fresh store is not empty: %+v", st)
	}
	err = s.Update(func(st *channels.State) error {
		addAccount(st, "a1")
		addAccount(st, "a2")
		st.DisabledModels["p"] = map[string]bool{"m1": true}
		st.ProviderOrder = append(st.ProviderOrder, "p", "q")
		return nil
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	loaded := s.State()
	if len(loaded.Accounts) != 2 || loaded.Accounts[0].ID != "a1" || loaded.Accounts[1].ID != "a2" {
		t.Fatalf("accounts = %+v", loaded.Accounts)
	}
	if !loaded.DisabledModels["p"]["m1"] {
		t.Fatalf("blacklist lost: %+v", loaded.DisabledModels)
	}
	if !reflect.DeepEqual(loaded.ProviderOrder, []string{"p", "q"}) {
		t.Fatalf("provider order = %v", loaded.ProviderOrder)
	}

	reopened, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := reopened.State(); !reflect.DeepEqual(got, loaded) {
		t.Fatalf("reload mismatch:\n got %+v\nwant %+v", got, loaded)
	}
}

// TestStoreUpdateErrorIsAtomic: a failing fn must leave both the in-memory
// state and the document untouched, and write no partial file.
func TestStoreUpdateErrorIsAtomic(t *testing.T) {
	dir := testutil.TempDir(t)
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Update(func(st *channels.State) error { addAccount(st, "a"); return nil }); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := s.State()

	err = s.Update(func(st *channels.State) error {
		addAccount(st, "b")
		st.ProviderOrder = append(st.ProviderOrder, "p")
		return errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Fatalf("update = %v, want the fn's error", err)
	}
	if got := s.State(); !reflect.DeepEqual(got, before) {
		t.Fatalf("failed update leaked into memory:\n got %+v\nwant %+v", got, before)
	}
	reopened, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := reopened.State(); !reflect.DeepEqual(got, before) {
		t.Fatalf("failed update reached disk:\n got %+v\nwant %+v", got, before)
	}
	if entries := dirEntryNames(t, dir); !reflect.DeepEqual(entries, []string{"state.json"}) {
		t.Fatalf("working files left behind: %v", entries)
	}
}

// TestStoreWriteFailureKeepsStateAndRemovesTmp drives the rename into a
// guaranteed failure (the document path is a directory) and checks the store
// neither adopts the new state nor leaves the temp file behind.
func TestStoreWriteFailureKeepsStateAndRemovesTmp(t *testing.T) {
	dir := testutil.TempDir(t)
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Update(func(st *channels.State) error { addAccount(st, "a"); return nil }); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Remove(stateFilePath(dir)); err != nil {
		t.Fatalf("remove document: %v", err)
	}
	if err := os.Mkdir(stateFilePath(dir), 0o700); err != nil {
		t.Fatalf("occupy document path: %v", err)
	}
	err = s.Update(func(st *channels.State) error { addAccount(st, "b"); return nil })
	if err == nil {
		t.Fatal("update over an un-replaceable target must fail")
	}
	st := s.State()
	if len(st.Accounts) != 1 || st.Accounts[0].ID != "a" {
		t.Fatalf("failed write adopted state: %+v", st.Accounts)
	}
	for _, name := range dirEntryNames(t, dir) {
		if strings.HasSuffix(name, ".tmp") {
			t.Fatalf("temp file left behind: %v", dirEntryNames(t, dir))
		}
	}
}

// TestStoreFileAndDirModes checks the brief's 0600/0700 requirement on unix;
// Windows carries no POSIX modes, so there the helper only asserts the paths
// exist — the store still ran the same calls.
func TestStoreFileAndDirModes(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "channels")
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Update(func(st *channels.State) error { addAccount(st, "a"); return nil }); err != nil {
		t.Fatalf("update: %v", err)
	}
	checkPerm(t, dir, 0o700)
	checkPerm(t, stateFilePath(dir), 0o600)
}

// TestStoreStateIsDeepCopy: every nested container of State() must be private
// to the caller.
func TestStoreStateIsDeepCopy(t *testing.T) {
	dir := testutil.TempDir(t)
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = s.Update(func(st *channels.State) error {
		addAccount(st, "a")
		st.Accounts[0].ModelRateLimits = map[string]int64{"m1": 1}
		st.DisabledModels["p"] = map[string]bool{"m2": true}
		st.ProviderOrder = append(st.ProviderOrder, "p")
		return nil
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	snap := s.State()
	snap.Accounts[0].Nickname = "mutated"
	snap.Accounts[0].ModelRateLimits["m1"] = 999
	snap.Accounts[0].ModelRateLimits["new"] = 1
	snap.DisabledModels["p"]["m2"] = false
	snap.DisabledModels["p"]["new"] = true
	snap.ProviderOrder[0] = "mutated"

	again := s.State()
	if again.Accounts[0].Nickname != "a" {
		t.Fatalf("account copy aliased: %+v", again.Accounts[0])
	}
	if !reflect.DeepEqual(again.Accounts[0].ModelRateLimits, map[string]int64{"m1": 1}) {
		t.Fatalf("rate-limit map aliased: %+v", again.Accounts[0].ModelRateLimits)
	}
	if !reflect.DeepEqual(again.DisabledModels["p"], map[string]bool{"m2": true}) {
		t.Fatalf("blacklist map aliased: %+v", again.DisabledModels)
	}
	if !reflect.DeepEqual(again.ProviderOrder, []string{"p"}) {
		t.Fatalf("order slice aliased: %v", again.ProviderOrder)
	}
}

// TestStoreSanitizesDirtyDocumentOnOpen feeds a hand-edited document: dirty
// rows and values must degrade per the reference sanitizers, unknown keys must
// survive until the next write and then disappear (whole-document replace).
func TestStoreSanitizesDirtyDocumentOnOpen(t *testing.T) {
	dir := testutil.TempDir(t)
	doc := `{
  "accounts": [
    {"id":"a","provider":"p","credentialRef":"R","enabled":false,"junk":1},
    {"provider":"p"},
    "not-an-object",
    {"id":"b","provider":"p","credentialRef":"R","createdAt":123,"modelRateLimits":{"m":99,"bad":"x"}}
  ],
  "disabledModels": {"p":{"m1":true,"m2":false,"m3":"yes"},"q":[]},
  "providerOrder": ["x","", "x", 7, "y"],
  "gatewayEnabled": false
}`
	if err := os.WriteFile(stateFilePath(dir), []byte(doc), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	st := s.State()
	if len(st.Accounts) != 2 || st.Accounts[0].ID != "a" || st.Accounts[1].ID != "b" {
		t.Fatalf("accounts = %+v", st.Accounts)
	}
	if st.Accounts[0].Enabled {
		t.Fatal("literal false was not preserved")
	}
	if st.Accounts[0].Nickname != "a" {
		t.Fatalf("nickname fallback: %+v", st.Accounts[0])
	}
	if st.Accounts[1].CreatedAt != 123 || !reflect.DeepEqual(st.Accounts[1].ModelRateLimits, map[string]int64{"m": 99}) {
		t.Fatalf("account b = %+v", st.Accounts[1])
	}
	if want := map[string]map[string]bool{"p": {"m1": true}}; !reflect.DeepEqual(st.DisabledModels, want) {
		t.Fatalf("blacklist = %+v, want %+v", st.DisabledModels, want)
	}
	if !reflect.DeepEqual(st.ProviderOrder, []string{"x", "y"}) {
		t.Fatalf("order = %v", st.ProviderOrder)
	}

	// Any accepted update re-encodes the whole document: the foreign key is
	// not this layer's to keep.
	if err := s.Update(func(*channels.State) error { return nil }); err != nil {
		t.Fatalf("update: %v", err)
	}
	blob, err := os.ReadFile(stateFilePath(dir))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if bytes.Contains(blob, []byte("gatewayEnabled")) || bytes.Contains(blob, []byte("junk")) {
		t.Fatalf("unknown keys survived the write: %s", blob)
	}
	if bytes.Contains(blob, []byte(`"m3"`)) || bytes.Contains(blob, []byte(`"m2"`)) {
		t.Fatalf("non-true blacklist entries survived the write: %s", blob)
	}
}

// TestOpenStoreRejectsCorruptDocument: a document that cannot be parsed is an
// error, never a silent empty start that the next write would overwrite.
func TestOpenStoreRejectsCorruptDocument(t *testing.T) {
	for name, doc := range map[string]string{
		"syntax":        `{ not json`,
		"not-an-object": `["a"]`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := testutil.TempDir(t)
			if err := os.WriteFile(stateFilePath(dir), []byte(doc), 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			if _, err := channels.OpenStore(dir); err == nil {
				t.Fatal("corrupt document opened without error")
			}
		})
	}
}

// TestStoreSerializesConcurrentUpdates: the mutex must make concurrent
// read-modify-write cycles lose nothing, in memory and on disk.
func TestStoreSerializesConcurrentUpdates(t *testing.T) {
	dir := testutil.TempDir(t)
	s, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- s.Update(func(st *channels.State) error {
				addAccount(st, fmt.Sprintf("g-%d", i))
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent update: %v", err)
		}
	}
	if got := len(s.State().Accounts); got != n {
		t.Fatalf("in-memory accounts = %d, want %d", got, n)
	}
	reopened, err := channels.OpenStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := len(reopened.State().Accounts); got != n {
		t.Fatalf("persisted accounts = %d, want %d", got, n)
	}
}

// TestDefaultStateDir pins the resolution order: FREELANE_CHANNELS_DIR →
// FREELANE_HOME/channels → ~/.freelane/channels.
func TestDefaultStateDir(t *testing.T) {
	t.Setenv(channels.EnvStateDir, "")
	t.Setenv(channels.EnvHome, "")

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	if got, want := channels.DefaultStateDir(), filepath.Join(home, ".freelane", "channels"); got != want {
		t.Fatalf("default = %q, want %q", got, want)
	}

	flHome := testutil.TempDir(t)
	t.Setenv(channels.EnvHome, flHome)
	if got, want := channels.DefaultStateDir(), filepath.Join(flHome, "channels"); got != want {
		t.Fatalf("FREELANE_HOME = %q, want %q", got, want)
	}

	channelsDir := testutil.TempDir(t)
	t.Setenv(channels.EnvStateDir, "  "+channelsDir+"  ")
	if got := channels.DefaultStateDir(); got != channelsDir {
		t.Fatalf("FREELANE_CHANNELS_DIR = %q, want %q (trimmed)", got, channelsDir)
	}
}

// checkPerm asserts a freshly created path's permission bits on unix. Windows
// carries no POSIX modes (everything stats as 0666 through the ACL mapping), so
// there the helper degrades to an existence check; the store still made the
// same calls, which is all a mutable-mode platform can honestly be asserted.
func checkPerm(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if got := fi.Mode().Perm(); got != want {
		t.Fatalf("%s: mode = %o, want %o", path, got, want)
	}
}

func dirEntryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
