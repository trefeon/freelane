package convert

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Onboarding front door for the universal tool-translation test suite.
// New here? Read the layers in this order:
//
//  1. Corpus (toolmap_corpus_test.go + testdata/tool_calls_corpus.json):
//     every registry-declared tool name of every inventoried harness,
//     replayed through the real ingress→egress path against the five wire
//     invariants (unique, grammar-legal, no foreign names, exact restore,
//     first-party classification), plus the OMP-family floor-only shape.
//  2. Golden wire (ir_wireproof_test.go + testdata/ir_wire_golden.json):
//     byte-pinned wire output for the representative requests (OMP floor,
//     pi core, custom mixed, pinned choice, tool-less).
//  3. Rename/restore matrix (tooltranslate_matrix_test.go here, and the
//     relay + ingress legs in backend/internal/server/
//     tooltranslate_matrix_test.go): the per-shape client→wire→client
//     round-trip rows that prove translation, not just mapping.
//  4. Per-surface conformance (backend/internal/server conformance_*,
//     floor_*, replay_*, tool_dedupe_restore, strict_tools): each harness
//     and each surface (chat/stream/Anthropic/Responses) proving egress
//     restores client names on its own relay path.
//
// This file asserts the suite's cross-artifact coherence — the agreements
// no single layer checks: corpus size (the 21-harness/637-name pin),
// corpus↔pack-manifest mapping (testdata/pack_manifest_contract.json), and
// golden↔canonical-definitions agreement.
func TestToolSuiteCorpusCounts(t *testing.T) {
	fx := loadCorpusFixture(t)
	const wantHarnesses, wantNames = 21, 637
	names := 0
	for _, h := range fx.Harnesses {
		names += len(h.Tools)
	}
	if len(fx.Harnesses) != wantHarnesses || names != wantNames {
		t.Errorf("corpus = %d harnesses/%d names, want %d/%d — regrow the fixture deliberately via scripts/extract-tool-calls.sh, then update this pin",
			len(fx.Harnesses), names, wantHarnesses, wantNames)
	}
}

// packContract mirrors testdata/pack_manifest_contract.json: the frozen
// five-pack set the HarnessPacks slice owns in backend/internal/convert/
// packs (packs.go: All/ByFamily/PackFor) plus the curated corpus-harness →
// pack table. Verification layer only: runtime reshape stays a total
// function (unknown/invalid passes through verbatim), this test pins the
// manifest schema and the mapping, never behavior.
type packContract struct {
	Packs              []string          `json:"packs"`
	PiWindowsVariantOf string            `json:"pi_windows_variant_of"`
	HarnessPack        map[string]string `json:"harness_pack"`
}

func loadPackContract(t *testing.T) packContract {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pack_manifest_contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c packContract
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// ompNameSignals are the name-decidable part of the OMP-family rule
// (isOMPToolset): the ADVISOR `advise` name, or two or more of the
// OMP-signature names.
var suiteOMPSignals = map[string]bool{
	"advise": true, "eval": true, "learn": true,
	"manage_skill": true, "context_notes": true,
}

func TestToolSuitePackContract(t *testing.T) {
	c := loadPackContract(t)
	frozen := map[string]bool{}
	for _, p := range c.Packs {
		frozen[p] = true
	}
	for _, want := range []string{"omp", "pi", "codex", "generic", "pi-windows"} {
		if !frozen[want] {
			t.Errorf("frozen pack %q missing from contract packs %q", want, c.Packs)
		}
	}
	if c.PiWindowsVariantOf != "pi" {
		t.Errorf("pi_windows_variant_of = %q, want pi (trivial-variant demo)", c.PiWindowsVariantOf)
	}

	fx := loadCorpusFixture(t)
	fixture := map[string]corpusHarness{}
	for _, h := range fx.Harnesses {
		fixture[h.Harness] = h
	}
	// Bijection: every fixture harness is mapped, and every mapped name is
	// a real fixture harness, to a frozen pack.
	for name := range fixture {
		pack, ok := c.HarnessPack[name]
		if !ok {
			t.Errorf("corpus harness %q has no pack mapping in the contract", name)
			continue
		}
		if !frozen[pack] {
			t.Errorf("harness %q maps to unfrozen pack %q", name, pack)
		}
	}
	for name, pack := range c.HarnessPack {
		if _, ok := fixture[name]; !ok {
			t.Errorf("contract maps unknown harness %q (to %q)", name, pack)
		}
	}
	// Curated mapping cross-checks (name-decidable, no behavior invented):
	for name, pack := range c.HarnessPack {
		h, ok := fixture[name]
		if !ok {
			continue
		}
		switch pack {
		case "omp":
			sigs, advise := 0, false
			for _, tool := range h.Tools {
				if tool.Name == "advise" {
					advise = true
				}
				if suiteOMPSignals[tool.Name] {
					sigs++
				}
			}
			if !advise && sigs < 2 {
				t.Errorf("harness %q maps to omp with %d name signals, want advise or 2+ signature names", name, sigs)
			}
		case "pi":
			if name != "pi" {
				t.Errorf("harness %q maps to pi without harness identity (only pi itself may)", name)
			}
		case "codex":
			if name != "codex" {
				t.Errorf("harness %q maps to codex without harness identity (only codex itself may)", name)
			}
		case "pi-windows":
			t.Errorf("harness %q maps to pi-windows, the detect-only demo variant with no fixture repo", name)
		}
	}
}

func TestToolSuiteGoldenCoherence(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(irGoldenDir(), irGoldenPath))
	if err != nil {
		t.Fatal(err)
	}
	var golden []irGoldenCase
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	wantCases := map[string]bool{
		"omp_floor": true, "pi_core": true, "custom_mixed": true,
		"pinned_choice": true, "no_tools": true,
	}
	if len(golden) != len(wantCases) {
		t.Fatalf("golden cases = %d, want %d (%v)", len(golden), len(wantCases), wantCases)
	}
	defs, err := canonicalToolDefs()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range golden {
		if !wantCases[c.Name] {
			t.Errorf("unexpected golden case %q", c.Name)
			continue
		}
		if len(c.Wire) == 0 {
			t.Errorf("case %s: empty wire bytes", c.Name)
			continue
		}
		var wire map[string]any
		if err := json.Unmarshal(c.Wire, &wire); err != nil {
			t.Errorf("case %s: wire is not JSON: %v", c.Name, err)
			continue
		}
		tools, _ := wire["tools"].([]any)
		if c.Name == "no_tools" {
			if len(tools) != 0 {
				t.Errorf("no_tools wire carries %d tools, want none", len(tools))
			}
			continue
		}
		// Golden wires must satisfy the strict-upstream contract the
		// corpus asserts live: unique, grammar-legal names.
		seen := map[string]bool{}
		for _, rawTool := range tools {
			fn, _ := rawTool.(map[string]any)["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if !wireNameGrammar.MatchString(name) {
				t.Errorf("case %s: golden wire name %q violates the wire grammar", c.Name, name)
			}
			if seen[name] {
				t.Errorf("case %s: duplicate golden wire name %q", c.Name, name)
			}
			seen[name] = true
		}
		if c.Name == "omp_floor" && len(tools) != len(defs)+2 {
			t.Errorf("omp_floor wire tools = %d, want %d canonical + end_turn + decide",
				len(tools), len(defs))
		}
	}
}
