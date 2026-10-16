package channels_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"freelane/app/internal/channels"
)

// TestAccountAvailable pins the reference's rate-limit filter
// (account-pool.ts:990-996): unknown/empty model or mark reads as available,
// a mark expires exactly at its reset instant.
func TestAccountAvailable(t *testing.T) {
	a := channels.Account{
		ID: "p-a", Provider: "p", CredentialRef: "R",
		ModelRateLimits: map[string]int64{"m": 2000, "zero": 0},
	}
	cases := []struct {
		name    string
		modelID string
		now     int64
		want    bool
	}{
		{"marked until reset", "m", 1500, false},
		{"at reset instant", "m", 2000, true},
		{"after reset", "m", 2500, true},
		{"no target model", "", 1500, true},
		{"no mark for model", "other", 1500, true},
		{"zero mark is not a mark", "zero", 1500, true},
	}
	for _, tc := range cases {
		if got := a.Available(tc.modelID, tc.now); got != tc.want {
			t.Errorf("%s: Available(%q, %d) = %v, want %v", tc.name, tc.modelID, tc.now, got, tc.want)
		}
	}
}

// TestSanitizeAccounts keeps only rows that can resolve a credential and fills
// the nickname fallback.
func TestSanitizeAccounts(t *testing.T) {
	in := []channels.Account{
		{Provider: "p", CredentialRef: "R"}, // no id
		{ID: "x", CredentialRef: "R"},       // no provider
		{ID: "y", Provider: "p"},            // no credential ref
		{ID: "z", Provider: "p", CredentialRef: "R"},
		{ID: "n", Provider: "p", CredentialRef: "R", Nickname: "kept"},
	}
	out := channels.SanitizeAccounts(in)
	if len(out) != 2 {
		t.Fatalf("kept %d rows, want 2: %+v", len(out), out)
	}
	if out[0].Nickname != "z" {
		t.Fatalf("nickname fallback = %q, want the id", out[0].Nickname)
	}
	if out[1].Nickname != "kept" {
		t.Fatalf("explicit nickname overridden: %+v", out[1])
	}
	if channels.SanitizeAccounts(nil) == nil {
		t.Fatal("SanitizeAccounts(nil) returned a nil slice")
	}
}

// TestAccountJSONCodec documents the tri-state rules materialized at decode:
// enabled/refreshable default true unless the literal JSON false is present,
// per-field dirt degrades instead of failing, and a non-object row becomes the
// zero row for SanitizeAccounts to drop.
func TestAccountJSONCodecDefaults(t *testing.T) {
	raw := `[
	  {"id":"e1","provider":"p","credentialRef":"R"},
	  {"id":"e2","provider":"p","credentialRef":"R","enabled":false,"refreshable":false},
	  {"id":"e3","provider":"p","credentialRef":"R","enabled":"yes"},
	  {"id":"e4","provider":"p","credentialRef":"R","enabled":true,"refreshable":true,
	   "nickname":"N","createdAt":123,"expiresAt":456,
	   "modelRateLimits":{"m1":99,"bad":"x","":7}},
	  5,
	  null
	]`
	var rows []channels.Account
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(rows) != 6 {
		t.Fatalf("decoded %d rows, want 6", len(rows))
	}
	if !rows[0].Enabled || !rows[0].Refreshable {
		t.Fatalf("absent enabled/refreshable must read as true: %+v", rows[0])
	}
	if rows[1].Enabled || rows[1].Refreshable {
		t.Fatalf("literal false must disable: %+v", rows[1])
	}
	if !rows[2].Enabled {
		t.Fatalf(`"yes" is not the literal false and must read as enabled: %+v`, rows[2])
	}
	if rows[3].Nickname != "N" || rows[3].CreatedAt != 123 || rows[3].ExpiresAt != 456 {
		t.Fatalf("scalar fields lost: %+v", rows[3])
	}
	if want := map[string]int64{"m1": 99}; !reflect.DeepEqual(rows[3].ModelRateLimits, want) {
		t.Fatalf("rate limits = %+v, want %+v", rows[3].ModelRateLimits, want)
	}
	if rows[4].ID != "" || rows[5].ID != "" {
		t.Fatalf("non-object rows must decode as zero rows: %+v %+v", rows[4], rows[5])
	}
	kept := channels.SanitizeAccounts(rows)
	if len(kept) != 4 {
		t.Fatalf("sanitize kept %d rows, want 4 (e1..e4)", len(kept))
	}
	if kept[0].Nickname != "e1" || kept[1].Nickname != "e2" {
		t.Fatalf("nickname fallback wrong: %+v", kept)
	}

	// A disabled row must survive a marshal/unmarshal round trip verbatim:
	// re-encoding is full-fidelity for rows this codec decoded.
	blob, err := json.Marshal(rows[1])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back channels.Account
	if err := json.Unmarshal(blob, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, rows[1]) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", back, rows[1])
	}
}
