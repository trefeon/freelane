package lanewire

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The classification matrix. Each row is one observed upstream answer and the
// ONE verdict it must produce (runbook §6).
func TestClassifyMatrix(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header http.Header
		body   string
		want   error
	}{
		{
			name:   "429 is a quota wall, never a dead model",
			status: 429,
			body:   `{"error":{"message":"slow down"}}`,
			want:   ErrRateLimited,
		},
		{
			name:   "a quota phrase on a 400 is still throttled",
			status: 400,
			body:   `{"error":{"message":"rate limit reached for this key"}}`,
			want:   ErrRateLimited,
		},
		{
			name:   "402 with Retry-After is a quota wall",
			status: 402,
			header: func() http.Header {
				h := http.Header{}
				h.Set("Retry-After", "39")
				return h
			}(),
			body: `{"status":402,"success":false,"error":{"code":"FREE_LIMIT","message":"Free limit reached: 1 reply every 45 seconds per network. Retry after 39s"}}`,
			want: ErrRateLimited,
		},
		{
			name:   "402 without Retry-After stays a refused request shape",
			status: 402,
			body:   `{"error":{"code":"payment_required"}}`,
			want:   ErrRequestRefused,
		},
		{
			name:   "401 says something about the client, not the model",
			status: 401,
			body:   `{"error":{"message":"missing key"}}`,
			want:   ErrCredentialRequired,
		},
		{
			name:   "403 free-tier gate is a credential demand",
			status: 403,
			body:   `{"error":{"message":"free tier can only be used from within the client"}}`,
			want:   ErrCredentialRequired,
		},
		{
			name:   "407 is a proxy auth demand",
			status: 407,
			want:   ErrCredentialRequired,
		},
		{
			name:   "400 with no vocabulary is a model verdict",
			status: 400,
			body:   `{"error":{"message":"the model does not support this request"}}`,
			want:   ErrModelUnavailable,
		},
		{
			name:   "404 is a model verdict",
			status: 404,
			body:   `{"error":{"code":"model_not_found"}}`,
			want:   ErrModelUnavailable,
		},
		{
			name:   "422 is a model verdict",
			status: 422,
			want:   ErrModelUnavailable,
		},
		{
			name:   "a region phrase inside the identifier band is a region block",
			status: 400,
			body:   `{"error":{"message":"not available in your country"}}`,
			want:   ErrRegionBlocked,
		},
		{
			name:   "a moderation phrase inside the identifier band is a content refusal",
			status: 400,
			body:   `{"error":{"message":"response flagged by moderation"}}`,
			want:   ErrContentRefused,
		},
		{
			name:   "an unmatched 4xx is a refused request shape",
			status: 405,
			body:   `{"error":{"message":"method not allowed"}}`,
			want:   ErrRequestRefused,
		},
		{
			name:   "503 is an upstream failure, never a model verdict",
			status: 503,
			body:   `{"error":{"message":"Service Unavailable"}}`,
			want:   ErrUpstream,
		},
		{
			name:   "502 with quota wording is still an upstream failure",
			status: 502,
			body:   `{"error":{"message":"rate limit exceeded"}}`,
			want:   ErrUpstream,
		},
		{
			name:   "no status at all (transport failure) has no verdict",
			status: 0,
			body:   `dial tcp: connection refused`,
			want:   ErrUpstream,
		},
		{
			name:   "5xx overrides a region phrase too",
			status: 500,
			body:   `{"error":{"message":"region service error"}}`,
			want:   ErrUpstream,
		},
		{
			name:   "a region phrase on a 401 is a credential demand, not a region block",
			status: 401,
			body:   `{"error":{"message":"unsupported country"}}`,
			want:   ErrCredentialRequired,
		},
		{
			name:   "moderation wording on a 429 is throttled, not a content refusal",
			status: 429,
			body:   `{"error":{"message":"filtered output: quota"}}`,
			want:   ErrRateLimited,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Classify(tc.status, tc.header, []byte(tc.body), "kilo", "m")
			if !errors.Is(err, tc.want) {
				t.Fatalf("Classify(%d, %q) = %v, want %v", tc.status, tc.body, err, tc.want)
			}
		})
	}
}

// The predicates must be strictly non-overlapping: for each vocabulary word,
// the statuses it may and may not speak for. A 5xx must never be captured by
// any word, because that is how a working model leaves the picker.
func TestClassifyVocabularyIsBandedByStatus(t *testing.T) {
	words := []string{
		"rate limit", "quota exceeded", "too many requests",
		"not available in your country", "unsupported country", "geo blocked",
		"moderation", "flagged", "filtered",
	}
	for _, word := range words {
		for _, status := range []int{400, 404, 422, 429, 500, 502, 503} {
			err := Classify(status, nil, []byte(`{"error":{"message":"`+word+`"}}`), "k", "m")
			if status >= 500 && !errors.Is(err, ErrUpstream) {
				t.Errorf("status %d with %q classified as %v, want ErrUpstream (every body match is guarded by status < 500)", status, word, err)
			}
			if status < 500 && errors.Is(err, ErrUpstream) {
				t.Errorf("status %d with %q classified as ErrUpstream, want a verdict", status, word)
			}
		}
	}
}

func TestClassifyExtractsTheMachineCode(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"OpenAI envelope code", `{"error":{"code":"PAID_MODEL_AUTH_REQUIRED","message":"x"}}`, "PAID_MODEL_AUTH_REQUIRED"},
		{"OpenAI envelope type", `{"error":{"type":"invalid_request_error"}}`, "invalid_request_error"},
		{"flat error_type", `{"error":{"code":"paid"},"error_type":"paid_model_auth_required"}`, "paid"},
		{"top-level code", `{"code":"model_not_found"}`, "model_not_found"},
		{"plain text", `not json at all`, ""},
		{"empty body", ``, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Classify(400, nil, []byte(tc.body), "k", "m").Code; got != tc.want {
				t.Fatalf("Code = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRetryAfterIsReadAndBounded(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"delta seconds", "30", 30 * time.Second},
		{"negative is ignored", "-5", 0},
		{"unparseable is ignored", "soon", 0},
		{"a growing hint is clamped", "86400", maxRetryAfter},
		{"empty is ignored", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			h.Set("Retry-After", tc.value)
			if got := Classify(429, h, nil, "k", "m").RetryAfter; got != tc.want {
				t.Fatalf("RetryAfter = %v, want %v", got, tc.want)
			}
		})
	}
	if got := Classify(429, nil, nil, "k", "m").RetryAfter; got != 0 {
		t.Errorf("RetryAfter with no header = %v, want 0", got)
	}
	h := http.Header{}
	h.Set("Retry-After", "39")
	if got := Classify(402, h, []byte(`{"error":{"code":"FREE_LIMIT"}}`), "poll", "openai-fast").RetryAfter; got != 39*time.Second {
		t.Errorf("RetryAfter on a 402 = %v, want 39s", got)
	}
}

// A free lane that grows its Retry-After must not be able to park a turn for
// an hour: the hint is clamped before any caller sees it.
func TestRetryAfterClampIsFiveMinutes(t *testing.T) {
	if maxRetryAfter != 5*time.Minute {
		t.Fatalf("maxRetryAfter = %v, want 5m", maxRetryAfter)
	}
}

// An error frame inside a 200 stream produced no content, so it is an
// upstream failure — never "this model is unavailable".
func TestStreamFrameErrorOnlyReadsErrorEnvelopes(t *testing.T) {
	if got := streamFrameError([]byte(`{"error":{"code":"paid_model_auth_required"}}`), "k", "m"); got == nil || !errors.Is(got, ErrUpstream) || !got.InStream {
		t.Errorf("an error frame classified as %v, want an in-stream ErrUpstream", got)
	}
	for _, healthy := range []string{
		`{"id":"chatcmpl-1","choices":[{"delta":{"content":"pong"}}]}`,
		`{"object":"chat.completion.chunk","choices":[{"delta":{"content":"the quota page"}}]}`,
		`{"choices":[{"delta":{"content":"region of the world"}}]}`,
		`{"usage":{"prompt_tokens":3}}`,
	} {
		if got := streamFrameError([]byte(healthy), "k", "m"); got != nil {
			t.Errorf("a healthy frame %q was classified as %v, want nil", healthy, got)
		}
	}
}

func TestErrorCarriesTheVerdictThroughUnwrap(t *testing.T) {
	err := &Error{Kind: ErrRegionBlocked, Status: 403, Code: "region", Lane: "ovh", Model: "m", Body: "nope"}
	if !errors.Is(err, ErrRegionBlocked) {
		t.Error("errors.Is cannot see the verdict through Unwrap")
	}
	var target *Error
	if !errors.As(error(err), &target) || target.Lane != "ovh" {
		t.Error("errors.As cannot recover the lane")
	}
	msg := err.Error()
	for _, want := range []string{"region blocked", "lane=ovh", "model=m", "status=403", "code=region", "body=nope"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error text %q is missing %q", msg, want)
		}
	}
}
