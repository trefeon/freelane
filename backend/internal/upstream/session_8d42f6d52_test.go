package upstream

import (
	"net/http"
	"strings"
	"testing"
)

// 8d42f6d52 wire port: new freebuff-session.ts admission flags parse as
// opaque passthrough (never switched on here; routing lives in the session
// manager / server mapping).

func parseState(t *testing.T, body string) *SessionState {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/freebuff/session", nil)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}}
	client, err := New("tok-a", testConfig("http://127.0.0.1:1", nil))
	if err != nil {
		t.Fatal(err)
	}
	st, err := client.parseSessionResponse(req, resp, body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return st
}

func TestParseDailyLimitReached(t *testing.T) {
	st := parseState(t, `{"status":"model_unavailable","requestedModel":"openai/gpt-6.1-sol","dailyLimitReached":true,"availableHours":"9am-5pm"}`)
	if !st.DailyLimitReached {
		t.Error("DailyLimitReached = false, want true")
	}
	if st.AvailableHours != "9am-5pm" {
		t.Errorf("AvailableHours = %q, want 9am-5pm", st.AvailableHours)
	}
	st2 := parseState(t, `{"status":"model_unavailable","requestedModel":"openai/gpt-6.1-sol"}`)
	if st2.DailyLimitReached {
		t.Error("DailyLimitReached = true on older server body, want false")
	}
}

func TestParseVerificationRequired(t *testing.T) {
	st := parseState(t, `{"status":"spend_limited","verificationRequired":true,"retryAfterMs":60000}`)
	if !st.VerificationRequired {
		t.Error("VerificationRequired = false, want true")
	}
	st2 := parseState(t, `{"status":"spend_limited","retryAfterMs":60000}`)
	if st2.VerificationRequired {
		t.Error("VerificationRequired = true on older server body, want false")
	}
}

func TestParseCountryVerificationSurface(t *testing.T) {
	st := parseState(t, `{"status":"active","instanceId":"i-1","countryVerified":true,"verificationCanChangeAccess":false,"verificationReason":"limited_region","countryUpsell":{"planId":"pro","headline":"Get more"}}`)
	if !st.CountryVerified {
		t.Error("CountryVerified = false, want true")
	}
	if st.VerificationCanChangeAccess == nil || *st.VerificationCanChangeAccess {
		t.Errorf("VerificationCanChangeAccess = %v, want pointer to false", st.VerificationCanChangeAccess)
	}
	if st.VerificationReason != "limited_region" {
		t.Errorf("VerificationReason = %q, want limited_region", st.VerificationReason)
	}
	if !strings.Contains(st.CountryUpsell, `"planId":"pro"`) {
		t.Errorf("CountryUpsell = %q, want planId pro passthrough", st.CountryUpsell)
	}
	// Absent on older servers: pointer stays nil (callers show the prompt),
	// reason/upsell stay zero.
	old := parseState(t, `{"status":"active","instanceId":"i-1"}`)
	if old.CountryVerified {
		t.Error("CountryVerified = true on older body, want false")
	}
	if old.VerificationCanChangeAccess != nil {
		t.Error("VerificationCanChangeAccess non-nil on older body, want nil (show prompt)")
	}
	if old.VerificationReason != "" || old.CountryUpsell != "" {
		t.Errorf("verification extras = %q/%q on older body, want empty", old.VerificationReason, old.CountryUpsell)
	}
	// Eligible member parses verbatim.
	elig := parseState(t, `{"status":"active","verificationCanChangeAccess":true,"verificationReason":"eligible"}`)
	if elig.VerificationCanChangeAccess == nil || !*elig.VerificationCanChangeAccess {
		t.Error("VerificationCanChangeAccess eligible not true")
	}
	if elig.VerificationReason != "eligible" {
		t.Errorf("VerificationReason = %q, want eligible", elig.VerificationReason)
	}
}

func TestParsePaymentFailedTierId(t *testing.T) {
	st := parseState(t, `{"status":"active","subscription":{"tierId":null,"paymentFailedTierId":"pro"}}`)
	if st.SubscriptionTierID != "" {
		t.Errorf("SubscriptionTierID = %q, want empty (null while paused)", st.SubscriptionTierID)
	}
	if st.SubscriptionPaymentFailedTierID != "pro" {
		t.Errorf("SubscriptionPaymentFailedTierID = %q, want pro", st.SubscriptionPaymentFailedTierID)
	}
	live := parseState(t, `{"status":"active","subscription":{"tierId":"pro"}}`)
	if live.SubscriptionTierID != "pro" {
		t.Errorf("SubscriptionTierID = %q, want pro", live.SubscriptionTierID)
	}
	if live.SubscriptionPaymentFailedTierID != "" {
		t.Errorf("SubscriptionPaymentFailedTierID = %q on live plan, want empty", live.SubscriptionPaymentFailedTierID)
	}
}
