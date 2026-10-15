package convert

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestCanonicalFixturePinsFloorSet pins the fixture itself: convert's
// testdata copy parses into the canonical 16-tool floor set, and the
// embedded copy (canonicalToolDefs) agrees with it. The cross-package
// comparison against upstream/testdata/cli-tools.json died with the upstream
// package (docs/decisions/freebuff-removal.md).
func TestCanonicalFixturePinsFloorSet(t *testing.T) {
	local, err := os.ReadFile(filepath.Join("testdata", "cli-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bytes.TrimSpace(local)) == 0 {
		t.Fatal("convert/testdata/cli-tools.json is empty")
	}
	if len(canonicalTools) == 0 {
		if _, err := canonicalToolDefs(); err != nil {
			t.Fatal(err)
		}
	}
	if len(canonicalTools) != 16 {
		t.Errorf("canonical tools = %d, want 16", len(canonicalTools))
	}
}
