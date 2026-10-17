// Ported from backend/internal/convert/layer_reviewfix_test.go (M0 slice 8).

package convert

// Regression for the 2026-08-31 review P3 (convert package purity): convert
// claims to be pure JSON functions with no I/O and no internal dependencies.
// The invariant was enforced by prose alone, and prose rotted (the package
// read os.Getenv directly). This guard mirrors config's
// TestConfigDoesNotImportTelemetry at the parser/importer level.

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// allowedInternal is the exact set of internal packages convert production
// files may import: none. convert is stdlib-only by construction (the
// vendor-gate attrib dependency died with the S2 removal slice).
var allowedInternal = map[string]bool{}

// TestConvertDoesNotImportPackageBoundary scans the package's non-test
// sources for internal imports: convert must not depend on any internal
// package (it is a pure JSON transformation layer).
func TestConvertDoesNotImportPackageBoundary(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, "freelane/app/internal/") && !allowedInternal[path] {
				t.Errorf("%s imports %s; convert must not import internal packages", name, path)
			}
		}
	}
}
