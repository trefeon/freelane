package convert

import "freebuff-proxy/backend/internal/attrib"

// The commit-attribution strip now lives in internal/attrib so convert and
// upstream share one copy (the free-tier gate keys on tool descriptions, so
// two hand-kept copies could diverge two request fingerprints on one
// account). See that package for the vendor source and the full rationale.
//
// This call site runs at serve time, inside canonicalToolDefs' sync.Once
// (race-safe: before any reader). The fixture (testdata/cli-tools.json)
// stays byte-identical to the vendor capture — parity tests pin that — so
// the strip runs here rather than in the fixture.
//
// Gate note: a description change is a fingerprint change — re-prove the wire
// live (single probe, stop on 503/403) after touching this.

func stripCommitAttribution(tools []any) {
	attrib.StripToolDefinitions(tools)
}

// noAttributionDescription is the pure string transform, kept as a named seam
// so this package's idempotence test reads against the served behavior.
func noAttributionDescription(desc string) string {
	return attrib.NoAttributionDescription(desc)
}
