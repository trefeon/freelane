package server

// admin_internal_test.go carries the package-internal admin regression pins.
//
// Retired with the pooled side (docs/decisions/freebuff-removal.md):
// TestUpdateEnvKeysRejectsNewline and TestUpdateAuthTokensEnvRejectsComma (the
// .env writer guards) died with the dual-write .env leg, and
// TestSyncTokensRejectsCommaRow died with the AUTH_TOKENS overlay mapping
// (admin.SyncTokensAfterMutation no longer exists).
