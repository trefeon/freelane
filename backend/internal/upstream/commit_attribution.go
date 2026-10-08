package upstream

import "freebuff-proxy/backend/internal/attrib"

// The commit-attribution strip now lives in internal/attrib so upstream and
// convert share one copy: the archtest matrix forbids upstream -> convert,
// which had forced two hand-kept copies of the anchors and the plain step.
// Divergence between them would be a request-fingerprint divergence on the
// same account, so the duplication was a real (if quiet) risk.
// See that package for the vendor source and the full rationale.

func stripCommitAttribution(tools []any) {
	attrib.StripToolDefinitions(tools)
}

// noAttributionDescription is the pure string transform, kept as a named seam
// so this package's idempotence test reads against the served behavior.
func noAttributionDescription(desc string) string {
	return attrib.NoAttributionDescription(desc)
}
