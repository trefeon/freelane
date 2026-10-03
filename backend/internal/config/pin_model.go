package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ParsePinModel parses PIN_MODEL: semicolon/newline separated entries, each
// exactly "<key>:<model>", e.g.
// "acct_01:z-ai/glm-5.2;hermes@example.com:deepseek/deepseek-v4-flash".
// Keys are stable account keys (account_id preferred, email fallback) —
// immune to roster reindexing when quarantined seats leave the pool.
// All-digit keys are the legacy form: AUTH_TOKENS slot positions ("0:..."),
// still accepted and resolved against the CURRENT pool order at write time
// (settings POST) and on every pool read (translated, then logged) — never
// cached across reindexes. A purely-numeric account id cannot be addressed
// directly (it reads as a legacy slot); pin such accounts by email.
// Empty input yields nil (feature off).
//
// Strict single-pin: an account takes exactly one model. Comma lists, extra
// colons and duplicate keys are an error — a silently-ignored pin would
// route quota to the wrong account.
func ParsePinModel(value string) (map[string]string, error) {
	pins := make(map[string]string)
	entries := strings.FieldsFunc(value, func(r rune) bool {
		return r == ';' || r == '\n' || r == '\r'
	})
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		parts := strings.Split(e, ":")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid PIN_MODEL entry %q (want <account>:<model>)", e)
		}
		key := strings.TrimSpace(parts[0])
		if key == "" {
			return nil, fmt.Errorf("invalid PIN_MODEL entry %q (empty account key)", e)
		}
		if n, err := strconv.Atoi(key); err == nil {
			// Legacy slot form: canonicalize ("00" -> "0") and keep the
			// range check for the validator; negatives stay rejected.
			if n < 0 {
				return nil, fmt.Errorf("invalid PIN_MODEL slot %q (want non-negative index)", key)
			}
			key = strconv.Itoa(n)
		}
		model := strings.TrimSpace(parts[1])
		if model == "" {
			return nil, fmt.Errorf("invalid PIN_MODEL entry %q (no model listed)", e)
		}
		if strings.Contains(model, ",") {
			return nil, fmt.Errorf("invalid PIN_MODEL entry %q (one model per account, no comma lists)", e)
		}
		if _, dup := pins[key]; dup {
			return nil, fmt.Errorf("invalid PIN_MODEL entry %q (account %q pinned twice)", e, key)
		}
		pins[key] = model
	}
	if len(pins) == 0 {
		return nil, nil
	}
	return pins, nil
}

// parsePinModel is the Load-path alias kept for the existing call sites and
// tests.
func parsePinModel(value string) (map[string]string, error) {
	return ParsePinModel(value)
}

// IsLegacyPinKey reports whether a parsed PIN_MODEL key is the legacy slot
// form (all digits: an AUTH_TOKENS position) rather than a stable account
// key. Numeric account ids read as legacy slots by design (see ParsePinModel).
func IsLegacyPinKey(key string) bool {
	if key == "" {
		return false
	}
	for i := range len(key) {
		if key[i] < '0' || key[i] > '9' {
			return false
		}
	}
	return true
}

// FormatPinModel renders the parsed PIN_MODEL map back to canonical
// "key:model;..." form for dashboard display and overlay persistence:
// legacy slot keys ascending first, then stable keys in byte order, so a
// mixed map round-trips deterministically.
func FormatPinModel(pins map[string]string) string {
	return formatPinModel(pins)
}

func formatPinModel(pins map[string]string) string {
	if len(pins) == 0 {
		return ""
	}
	var nums []int
	var keys []string
	for k := range pins {
		if IsLegacyPinKey(k) {
			n, _ := strconv.Atoi(k)
			nums = append(nums, n)
		} else {
			keys = append(keys, k)
		}
	}
	sort.Ints(nums)
	sort.Strings(keys)
	parts := make([]string, 0, len(pins))
	for _, n := range nums {
		k := strconv.Itoa(n)
		parts = append(parts, k+":"+pins[k])
	}
	for _, k := range keys {
		parts = append(parts, k+":"+pins[k])
	}
	return strings.Join(parts, ";")
}
