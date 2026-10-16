package channels_test

import (
	"errors"
	"reflect"
	"testing"

	"freelane/app/internal/channels"
)

func selectionState() channels.State {
	return channels.State{
		Accounts: []channels.Account{
			{ID: "a", Provider: "p", CredentialRef: "R", Enabled: true},
			{ID: "b", Provider: "p", CredentialRef: "R", Enabled: false},
			{ID: "c", Provider: "p", CredentialRef: "R", Enabled: true, ModelRateLimits: map[string]int64{"m": 2000}},
			{ID: "d", Provider: "p", CredentialRef: "R", Enabled: true, ModelRateLimits: map[string]int64{"m": 500}},
			{ID: "e", Provider: "q", CredentialRef: "R", Enabled: true},
		},
		DisabledModels: map[string]map[string]bool{},
		ProviderOrder:  []string{},
	}
}

// TestSelectAccounts checks the candidate filter (enabled, model not
// rate-limited) and that state order is the selection order.
func TestSelectAccounts(t *testing.T) {
	st := selectionState()
	const now = 1000

	if got := ids(channels.SelectAccounts(st, "p", "m", 0, now)); !reflect.DeepEqual(got, []string{"a", "d"}) {
		t.Fatalf("p/m = %v, want [a d]", got)
	}
	// Empty model id skips the rate-limit filter but not the enabled filter.
	if got := ids(channels.SelectAccounts(st, "p", "", 0, now)); !reflect.DeepEqual(got, []string{"a", "c", "d"}) {
		t.Fatalf("p/(no model) = %v, want [a c d]", got)
	}
	if got := ids(channels.SelectAccounts(st, "q", "m", 0, now)); !reflect.DeepEqual(got, []string{"e"}) {
		t.Fatalf("q/m = %v, want [e]", got)
	}

	// The rotation budget truncates, and it is a per-call value: the same
	// state serves a provider with limit 1 and one with limit 2.
	if got := ids(channels.SelectAccounts(st, "p", "", 1, now)); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("p/(no model) limit 1 = %v, want [a]", got)
	}
	if got := ids(channels.SelectAccounts(st, "p", "", 2, now)); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("p/(no model) limit 2 = %v, want [a c]", got)
	}
	if got := ids(channels.SelectAccounts(st, "q", "", 5, now)); !reflect.DeepEqual(got, []string{"e"}) {
		t.Fatalf("q/(no model) limit 5 = %v, want [e]", got)
	}
	// A non-positive limit means "everything available" (the caller is
	// honoring RotationUntilExhausted).
	if got := ids(channels.SelectAccounts(st, "p", "m", -1, now)); !reflect.DeepEqual(got, []string{"a", "d"}) {
		t.Fatalf("p/m limit -1 = %v, want [a d]", got)
	}
	if got := channels.SelectAccounts(st, "nope", "m", 0, now); len(got) != 0 {
		t.Fatalf("unknown provider selected %v", got)
	}
}

// TestSelectAccountsSharesNoSliceWithState makes sure a caller appending to the
// result cannot write through into the state's backing array.
func TestSelectAccountsResultIsIndependent(t *testing.T) {
	st := selectionState()
	sel := channels.SelectAccounts(st, "p", "", 0, 1000)
	sel = append(sel, channels.Account{ID: "injected"})
	sel[0].ID = "mutated"
	if st.Accounts[0].ID != "a" {
		t.Fatalf("selection result aliases state: %+v", st.Accounts[0])
	}
}

// TestSetModelRateLimitOnlyLaterWins pins updateModelRateLimit's rule
// (account-pool.ts:1066-1103): an existing mark at least as late as the
// incoming one wins, an earlier one is extended.
func TestSetModelRateLimitOnlyLaterWins(t *testing.T) {
	st := channels.State{Accounts: []channels.Account{{ID: "a", Provider: "p", CredentialRef: "R", Enabled: true}}}

	if !channels.SetModelRateLimit(&st, "a", "m", 1000) {
		t.Fatal("first mark not applied")
	}
	if channels.SetModelRateLimit(&st, "a", "m", 500) {
		t.Fatal("shorter mark must not apply")
	}
	if got := st.Accounts[0].ModelRateLimits["m"]; got != 1000 {
		t.Fatalf("mark = %d, want 1000", got)
	}
	if channels.SetModelRateLimit(&st, "a", "m", 1000) {
		t.Fatal("equal mark must not rewrite")
	}
	if !channels.SetModelRateLimit(&st, "a", "m", 2000) {
		t.Fatal("longer mark not applied")
	}
	if got := st.Accounts[0].ModelRateLimits["m"]; got != 2000 {
		t.Fatalf("mark = %d, want 2000", got)
	}
	if channels.SetModelRateLimit(&st, "missing", "m", 3000) {
		t.Fatal("unknown account must be a no-op")
	}
}

// TestSetProviderEnabledMatrix pins provider.setEnabled's bulk semantics
// (channel-pack-rpc.ts:3772-3830): disabling requires a non-empty catalog and
// merges it into the blacklist while disabling the provider's accounts;
// enabling clears the blacklist wholesale and re-enables them.
func TestSetProviderEnabledMatrix(t *testing.T) {
	st := channels.State{
		Accounts: []channels.Account{
			{ID: "p-a1", Provider: "p", CredentialRef: "R1", Enabled: true},
			{ID: "p-a2", Provider: "p", CredentialRef: "R2", Enabled: true},
			{ID: "q-b1", Provider: "q", CredentialRef: "R3", Enabled: true},
		},
		DisabledModels: map[string]map[string]bool{"p": {"old": true}},
		ProviderOrder:  []string{"p", "q"},
	}
	before := channels.State{
		Accounts:       append([]channels.Account{}, st.Accounts...),
		DisabledModels: map[string]map[string]bool{"p": {"old": true}},
		ProviderOrder:  []string{"p", "q"},
	}

	err := channels.SetProviderEnabled(&st, "p", false, nil)
	if !errors.Is(err, channels.ErrEmptyCatalog) {
		t.Fatalf("empty catalog disable = %v, want ErrEmptyCatalog", err)
	}
	if !reflect.DeepEqual(st, before) {
		t.Fatalf("refused disable mutated state:\n got %+v\nwant %+v", st, before)
	}
	if err := channels.SetProviderEnabled(&st, "p", false, []string{}); !errors.Is(err, channels.ErrEmptyCatalog) {
		t.Fatalf("empty slice disable = %v, want ErrEmptyCatalog", err)
	}

	if err := channels.SetProviderEnabled(&st, "p", false, []string{"m1", "m2", ""}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	want := map[string]bool{"old": true, "m1": true, "m2": true}
	if !reflect.DeepEqual(st.DisabledModels["p"], want) {
		t.Fatalf("blacklist = %+v, want %+v", st.DisabledModels["p"], want)
	}
	if st.Accounts[0].Enabled || st.Accounts[1].Enabled {
		t.Fatalf("p accounts still enabled: %+v", st.Accounts)
	}
	if !st.Accounts[2].Enabled || !reflect.DeepEqual(st.ProviderOrder, []string{"p", "q"}) {
		t.Fatalf("disable leaked into other providers: %+v / %v", st.Accounts[2], st.ProviderOrder)
	}

	if err := channels.SetProviderEnabled(&st, "p", true, nil); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, ok := st.DisabledModels["p"]; ok {
		t.Fatalf("enable did not clear the blacklist: %+v", st.DisabledModels)
	}
	if !st.Accounts[0].Enabled || !st.Accounts[1].Enabled {
		t.Fatalf("enable did not re-enable accounts: %+v", st.Accounts)
	}
	if err := channels.SetProviderEnabled(&st, "", true, nil); err == nil {
		t.Fatal("empty provider accepted")
	}
}

// TestSetModelDisabled pins the key-deletion semantics: closing writes true,
// opening deletes, and an emptied provider map disappears.
func TestSetModelDisabled(t *testing.T) {
	st := channels.State{DisabledModels: map[string]map[string]bool{}}
	if err := channels.SetModelDisabled(&st, "p", "m1", true); err != nil {
		t.Fatalf("close m1: %v", err)
	}
	if err := channels.SetModelDisabled(&st, "p", "m2", true); err != nil {
		t.Fatalf("close m2: %v", err)
	}
	if !st.DisabledModels["p"]["m1"] || !st.DisabledModels["p"]["m2"] {
		t.Fatalf("blacklist = %+v", st.DisabledModels)
	}
	if err := channels.SetModelDisabled(&st, "p", "m1", false); err != nil {
		t.Fatalf("open m1: %v", err)
	}
	if _, ok := st.DisabledModels["p"]["m1"]; ok {
		t.Fatalf("opening left the key behind: %+v", st.DisabledModels)
	}
	if err := channels.SetModelDisabled(&st, "p", "m2", false); err != nil {
		t.Fatalf("open m2: %v", err)
	}
	if _, ok := st.DisabledModels["p"]; ok {
		t.Fatalf("emptied provider map not removed: %+v", st.DisabledModels)
	}
	if err := channels.SetModelDisabled(&st, "", "m", true); err == nil {
		t.Fatal("empty provider accepted")
	}
	if err := channels.SetModelDisabled(&st, "p", "", true); err == nil {
		t.Fatal("empty model id accepted")
	}
}

func ids(accounts []channels.Account) []string {
	out := make([]string, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, a.ID)
	}
	return out
}
