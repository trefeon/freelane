package server

import (
	"testing"
)

// TestUpdateEnvKeysRejectsNewline and TestUpdateAuthTokensEnvRejectsComma
// (the .env writer guards) are removed with the dual-write .env leg
// (unified-store): files are boot seed only, never written. The comma
// guard survives in syncTokensAfterMutation (the overlay AUTH_TOKENS row
// is comma-joined) and is covered by TestSyncTokensRejectsCommaRow below.

// TestSyncTokensRejectsCommaRow pins the surviving comma guard: a token
// carrying an interior comma would split on the next derive, so the whole
// mutation is rejected before any pool change or spill enqueue.
func TestSyncTokensRejectsCommaRow(t *testing.T) {
	s := newReviewFixServer(t, "AUTH_TOKENS=tok-0\n", nil)
	st := attachShadowStore(t, s)
	if err := s.admin.SyncTokensAfterMutation([]string{"tok-0", "cb,bad"}); err == nil {
		t.Fatal("syncTokensAfterMutation with comma-bearing token = nil error, want rejection")
	}
	// Nothing spilled: the overlay row still holds the pre-mutation state
	// (absent — no row was ever written for this store).
	s.admin.FlushSettingsSpill()
	if v, ok, _ := st.GetSetting("config:AUTH_TOKENS"); ok {
		t.Errorf("config:AUTH_TOKENS = %q after rejected mutation, want absent", v)
	}
	if got := s.admin.CurrentConfig().AuthTokens; len(got) != 1 || got[0] != "tok-0" {
		t.Errorf("mem AuthTokens = %v after rejected mutation, want unchanged pool", got)
	}
}
