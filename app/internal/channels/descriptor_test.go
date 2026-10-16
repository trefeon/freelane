package channels_test

import (
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"freelane/app/internal/channels"
)

// TestDescriptorRegistryRoundTrip registers a full-surface descriptor, checks
// lookup fidelity, and proves both directions of copy isolation: mutating the
// value handed to Register and the value returned by Get must not reach the
// registry.
func TestDescriptorRegistryRoundTrip(t *testing.T) {
	id := uniqueDescriptorID("test-registry-a")
	d := channels.Descriptor{
		ID:            id,
		DisplayName:   "Registry A",
		Website:       "https://a.example",
		Wire:          channels.WireOpenAIChat,
		ChatURL:       "https://a.example/v1/chat/completions",
		ModelsURL:     "https://a.example/v1/models",
		BalanceURL:    "https://a.example/v1/balance",
		ProductCode:   "code-a",
		ClientVersion: "1.2.3",
		UserAgent:     "A/1.2.3",
		UserAgentByModelPrefix: map[string]string{
			"gpt-": "A-intl/1.2.3",
		},
		ClientHeaders: map[string]string{"X-App-Id": "app-a"},
		FallbackModels: []channels.Model{
			{
				ID: "m-a", Name: "Model A", ContextWindow: 200000, MaxOutputTokens: 64000,
				SupportsImages:         true,
				ReasoningEfforts:       []channels.Effort{"low", "high"},
				DefaultReasoningEffort: "high",
			},
			{ID: "m-hidden", Name: "Hidden", Hidden: true},
		},
		MaxRequestBodyBytes: 64 << 20,
		RotationLimit:       2,
	}
	if err := channels.Register(d); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := channels.Register(d); !errors.Is(err, channels.ErrDuplicateID) {
		t.Fatalf("second register = %v, want ErrDuplicateID", err)
	}
	got, ok := channels.Get(id)
	if !ok {
		t.Fatal("Get missed a registered id")
	}
	if !reflect.DeepEqual(got, d) {
		t.Fatalf("Get round trip mismatch:\n got %+v\nwant %+v", got, d)
	}

	// Mutating the caller's copy after registration must not reach the table…
	d.ClientHeaders["X-App-Id"] = "mutated"
	d.UserAgentByModelPrefix["gpt-"] = "mutated"
	d.FallbackModels[0].ReasoningEfforts[0] = "mutated"
	// …and neither must mutating the copy Get handed out.
	got.ClientHeaders["X-New"] = "mutated"
	got.FallbackModels[1].ReasoningEfforts = []channels.Effort{"mutated"}

	again, ok := channels.Get(id)
	if !ok {
		t.Fatal("Get missed after mutations")
	}
	if again.ClientHeaders["X-App-Id"] != "app-a" || len(again.ClientHeaders) != 1 {
		t.Fatalf("caller mutation leaked into the registry: %+v", again.ClientHeaders)
	}
	if again.UserAgentByModelPrefix["gpt-"] != "A-intl/1.2.3" {
		t.Fatalf("UA override mutated: %+v", again.UserAgentByModelPrefix)
	}
	if again.FallbackModels[0].ReasoningEfforts[0] != "low" {
		t.Fatalf("effort slice mutated: %+v", again.FallbackModels[0].ReasoningEfforts)
	}
	if again.FallbackModels[1].ReasoningEfforts != nil {
		t.Fatalf("nil effort slice came back non-nil: %+v", again.FallbackModels[1].ReasoningEfforts)
	}
	if _, ok := channels.Get("test-registry-missing"); ok {
		t.Fatal("Get returned ok for an unknown id")
	}
}

// TestDescriptorRegistryAllOrder checks All() returns every registration in
// registration order.
func TestDescriptorRegistryAllOrder(t *testing.T) {
	first := channels.Descriptor{ID: uniqueDescriptorID("test-registry-order-1"), Wire: channels.WireAnthropicMessages}
	second := channels.Descriptor{ID: uniqueDescriptorID("test-registry-order-2"), Wire: channels.WireCustom}
	if err := channels.Register(first); err != nil {
		t.Fatalf("register first: %v", err)
	}
	if err := channels.Register(second); err != nil {
		t.Fatalf("register second: %v", err)
	}
	all := channels.All()
	i1, i2 := indexOfDescriptor(all, first.ID), indexOfDescriptor(all, second.ID)
	if i1 == -1 || i2 == -1 {
		t.Fatalf("All() lost a descriptor: %v", idsOf(all))
	}
	if i1 >= i2 {
		t.Fatalf("registration order broken: %s at %d, %s at %d", first.ID, i1, second.ID, i2)
	}
}

// TestDescriptorRegistryValidation rejects malformed registrations without
// publishing anything.
func TestDescriptorRegistryValidation(t *testing.T) {
	if err := channels.Register(channels.Descriptor{ID: "   ", Wire: channels.WireCustom}); err == nil {
		t.Fatal("empty id accepted")
	}
	badWire := channels.Descriptor{ID: uniqueDescriptorID("test-registry-bad-wire"), Wire: "not-a-wire"}
	if err := channels.Register(badWire); err == nil {
		t.Fatal("unknown wire accepted")
	}
	if _, ok := channels.Get(badWire.ID); ok {
		t.Fatal("rejected registration was published")
	}
}

func indexOfDescriptor(all []channels.Descriptor, id string) int {
	for i, d := range all {
		if d.ID == id {
			return i
		}
	}
	return -1
}

// uniqueDescriptorID makes registry ids unique per test run, so the shared
// package-level registry survives -count>1 without duplicate-registration
// failures.
func uniqueDescriptorID(base string) string {
	return fmt.Sprintf("%s-%d", base, atomic.AddInt64(&descriptorIDSeq, 1))
}

var descriptorIDSeq int64

func idsOf(all []channels.Descriptor) []string {
	ids := make([]string, 0, len(all))
	for _, d := range all {
		ids = append(ids, d.ID)
	}
	return ids
}
