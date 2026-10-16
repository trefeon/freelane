package gateway_test

// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// Cases mirrored from the reference's own suites: scripts/retry-safety-test.mjs
// (the 4xx carve-out and the 408/425 exception), scripts/freetier-gate-test.mjs
// (the client gate and its neighbours), scripts/eac-auth-test.mjs (the
// authorization gate), scripts/picker-test.mjs (the verdict table and the
// membership rule) and scripts/kilo-test.mjs (the envelope reshape).

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"freelane/app/internal/gateway"
)

// wafPage is the whole HTML error page a front proxy answers hard failures
// with — the shape the classifier has to name as a proxy, not as a credential.
const wafPage = `<!DOCTYPE html>
<html><head><title>403 Forbidden</title></head>
<body><h1>403 Forbidden</h1><p>Request blocked (WAF)</p></body></html>`

func TestClassifyFailure(t *testing.T) {
	tests := []struct {
		name string
		// messageContains checks a message the classifier replaces with its own
		// reduction (or one too long to restate here) instead of pinning it.
		messageContains string
		status          int
		body            string
		retryAfter      string
		want            gateway.UpstreamError
	}{
		// ── region ───────────────────────────────────────────────────────────
		{
			name:   "a region refusal is its own code, not a credential",
			status: 403,
			body:   `{"error":{"type":"RegionError","message":"This model is not available in your country."}}`,
			want: gateway.UpstreamError{
				Message: "This model is not available in your country.",
				Code:    gateway.CodeRegion, Status: 403, Type: "RegionError",
			},
		},
		{
			name:   "the wording alone carries a region refusal",
			status: 400,
			body:   `{"error":{"message":"this id has no support in your region"}}`,
			want: gateway.UpstreamError{
				Message: "this id has no support in your region",
				Code:    gateway.CodeRegion, Status: 400,
			},
		},
		// ── quota ────────────────────────────────────────────────────────────
		{
			name:       "a 429 is the quota, with the reported reset",
			status:     429,
			body:       `{"error":{"message":"too many requests"}}`,
			retryAfter: "120",
			want: gateway.UpstreamError{
				Message: "too many requests",
				Code:    gateway.CodeQuota, Status: 429, ProviderRetryAfterMs: 120000,
			},
		},
		{
			name:   "the quota type is recognized under any status",
			status: 400,
			body:   `{"error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`,
			want: gateway.UpstreamError{
				Message: "Free usage limit reached",
				Code:    gateway.CodeQuota, Status: 400, Type: "FreeUsageLimitError",
			},
		},
		{
			name:   "quota wording outranks the status it arrived under",
			status: 500,
			body:   `{"error":{"message":"rate limit exceeded"}}`,
			want: gateway.UpstreamError{
				Message: "rate limit exceeded",
				Code:    gateway.CodeQuota, Status: 500,
			},
		},
		// ── the hop that mangled the request ─────────────────────────────────
		{
			name:            "a signature refusal names the transit, not the credential",
			status:          403,
			body:            `{"error":{"type":"signature_error","message":"signature rejected"}}`,
			messageContains: "request body was modified in transit",
			want: gateway.UpstreamError{
				Code: gateway.CodeTransport, Status: 403, Type: "signature_error", SignatureRejected: true,
			},
		},
		// ── the authorization gate ───────────────────────────────────────────
		{
			name:   "the per-user gate keeps its own code and reason",
			status: 401,
			body:   `{"error":{"message":"需要 GitHub 授权：请在插件设置页用 GitHub 登录，并 star 仓库后使用 EAC 模型","type":"AuthorizationRequired","reason":"missing"}}`,
			want: gateway.UpstreamError{
				Message: "需要 GitHub 授权：请在插件设置页用 GitHub 登录，并 star 仓库后使用 EAC 模型",
				Code:    gateway.CodeAuthorization, Status: 401, Type: "AuthorizationRequired", Reason: "missing",
			},
		},
		{
			name:   "and the wording alone classifies the same way",
			status: 401,
			body:   `{"error":{"message":"GitHub 授权无效"}}`,
			want: gateway.UpstreamError{
				Message: "GitHub 授权无效",
				Code:    gateway.CodeAuthorization, Status: 401,
			},
		},
		// ── the client gate ──────────────────────────────────────────────────
		{
			name:   "a client gate is a lane lock, not a credential",
			status: 403,
			body:   `{"error":{"type":"FreeTierError","message":"OpenCode's free tier can only be used from within OpenCode."}}`,
			want: gateway.UpstreamError{
				Message: "OpenCode's free tier can only be used from within OpenCode.",
				Code:    gateway.CodeLaneLocked, Status: 403, Type: "FreeTierError",
			},
		},
		{
			name:   "the prose alone classifies as a lane lock too",
			status: 403,
			body:   `{"error":{"message":"OpenCode's free tier can only be used from within OpenCode."}}`,
			want: gateway.UpstreamError{
				Message: "OpenCode's free tier can only be used from within OpenCode.",
				Code:    gateway.CodeLaneLocked, Status: 403,
			},
		},
		// ── credential vs front proxy ────────────────────────────────────────
		{
			name:   "a plain 401 is still the credential",
			status: 401,
			body:   `{"error":{"type":"authentication_error","message":"invalid api key"}}`,
			want: gateway.UpstreamError{
				Message: "invalid api key",
				Code:    gateway.CodeCredential, Status: 401, Type: "authentication_error",
			},
		},
		{
			name:            "a WAF's 403 is the proxy, not the credential store",
			status:          403,
			body:            wafPage,
			messageContains: "WAF or body-size limit in front of the gateway",
			want: gateway.UpstreamError{
				Code: gateway.CodeClient, Status: 403,
			},
		},
		{
			name:            "a page reduced to one line reads the same way",
			status:          403,
			body:            `{"error":{"message":"the proxy answered HTTP 403 with an HTML error page"}}`,
			messageContains: "with an HTML error page",
			want: gateway.UpstreamError{
				Code: gateway.CodeClient, Status: 403,
			},
		},
		{
			name:            "an HTML page at 502 stays the gateway's own trouble",
			status:          502,
			body:            wafPage,
			messageContains: "WAF or body-size limit in front of the gateway",
			want: gateway.UpstreamError{
				Code: gateway.CodeServer, Status: 502,
			},
		},
		// ── the model verdict, and its wording ───────────────────────────────
		{
			name:   "a model refusal is retryable-framed but marked unavailable",
			status: 400,
			body:   `{"error":{"type":"ModelError","message":"Model is unavailable."}}`,
			want: gateway.UpstreamError{
				Message: "Model is unavailable.",
				Code:    gateway.CodeServer, Status: 400, Type: "ModelError", Unavailable: true,
			},
		},
		{
			name:   "not supported is the same verdict",
			status: 400,
			body:   `{"error":{"message":"this model is not supported here"}}`,
			want: gateway.UpstreamError{
				Message: "this model is not supported here",
				Code:    gateway.CodeServer, Status: 400, Unavailable: true,
			},
		},
		{
			name:   "the unknown-model wording is the probe's rule, not the classifier's",
			status: 0,
			body:   `{"error":{"message":"unknown model: not-a-thing"}}`,
			want: gateway.UpstreamError{
				Message: "unknown model: not-a-thing",
				Code:    gateway.CodeServer,
			},
		},
		// ── the 4xx carve-out ────────────────────────────────────────────────
		{
			name:   "a 400 is the request's own fault and never retried",
			status: 400,
			body:   `{"error":{"type":"invalid_request_error","message":"messages: an assistant message with no content precedes tool calls."}}`,
			want: gateway.UpstreamError{
				Message: "messages: an assistant message with no content precedes tool calls.",
				Code:    gateway.CodeClient, Status: 400, Type: "invalid_request_error",
			},
		},
		{
			name:   "a 404 the wording does not explain is still the request's",
			status: 404,
			body:   `{"error":{"message":"No such model: jev-1.13-free"}}`,
			want: gateway.UpstreamError{
				Message: "No such model: jev-1.13-free",
				Code:    gateway.CodeClient, Status: 404,
			},
		},
		{
			name:   "a 422 route refusal likewise",
			status: 422,
			body:   `{"error":{"message":"unprocessable entity: messages[3].tool_calls is malformed"}}`,
			want: gateway.UpstreamError{
				Message: "unprocessable entity: messages[3].tool_calls is malformed",
				Code:    gateway.CodeClient, Status: 422,
			},
		},
		{
			name:   "408 is the gateway's own timing, so a re-send can answer",
			status: 408,
			body:   `{"error":{"message":"upstream timed out"}}`,
			want: gateway.UpstreamError{
				Message: "upstream timed out",
				Code:    gateway.CodeServer, Status: 408,
			},
		},
		{
			name:   "and so is 425",
			status: 425,
			body:   `{"error":{"message":"upstream sent nothing"}}`,
			want: gateway.UpstreamError{
				Message: "upstream sent nothing",
				Code:    gateway.CodeServer, Status: 425,
			},
		},
		// ── 5xx ──────────────────────────────────────────────────────────────
		{
			name:   "a 500 is the gateway's trouble, retryable",
			status: 500,
			body:   `{"error":{"message":"Internal server error"}}`,
			want: gateway.UpstreamError{
				Message: "Internal server error",
				Code:    gateway.CodeServer, Status: 500,
			},
		},
		{
			name:   "the 503 reason phrase is not a verdict about the model",
			status: 503,
			body:   `{"error":{"message":"Service Unavailable"}}`,
			want: gateway.UpstreamError{
				Message: "Service Unavailable",
				Code:    gateway.CodeServer, Status: 503,
			},
		},
		// ── degenerate bodies ────────────────────────────────────────────────
		{
			name:   "an empty body falls back to the status",
			status: 400,
			want: gateway.UpstreamError{
				Message: "upstream HTTP 400",
				Code:    gateway.CodeClient, Status: 400,
			},
		},
		{
			name:   "an empty body with no status at all",
			status: 0,
			want: gateway.UpstreamError{
				Message: "upstream HTTP 0",
				Code:    gateway.CodeServer,
			},
		},
		{
			name:   "a bare text body is kept as the message",
			status: 502,
			body:   "bad gateway",
			want: gateway.UpstreamError{
				Message: "bad gateway",
				Code:    gateway.CodeServer, Status: 502,
			},
		},
		{
			name:   "an error that is not an object carries no message",
			status: 400,
			body:   `{"error":"boom"}`,
			want: gateway.UpstreamError{
				Message: "upstream HTTP 400",
				Code:    gateway.CodeClient, Status: 400,
			},
		},
		{
			name:   "a payload that is not an object does not either",
			status: 400,
			body:   `"just a string"`,
			want: gateway.UpstreamError{
				Message: "upstream HTTP 400",
				Code:    gateway.CodeClient, Status: 400,
			},
		},
		{
			name:   "the envelope itself may be the error",
			status: 401,
			body:   `{"type":"authentication_error","message":"bad key"}`,
			want: gateway.UpstreamError{
				Message: "bad key",
				Code:    gateway.CodeCredential, Status: 401, Type: "authentication_error",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := gateway.ClassifyFailure(test.status, []byte(test.body), test.retryAfter)
			if got == nil {
				t.Fatalf("ClassifyFailure(%d, %q, %q) returned nil", test.status, test.body, test.retryAfter)
			}
			want := test.want
			if test.messageContains != "" {
				if !strings.Contains(got.Message, test.messageContains) {
					t.Errorf("message %q does not carry %q", got.Message, test.messageContains)
				}
				want.Message = got.Message
			}
			if *got != want {
				t.Errorf("ClassifyFailure(%d, %q, %q):\n got %+v\nwant %+v", test.status, test.body, test.retryAfter, *got, want)
			}
		})
	}
}

func TestClassifyKiloFailure(t *testing.T) {
	tests := []struct {
		name            string
		messageContains string
		status          int
		body            string
		retryAfter      string
		want            gateway.UpstreamError
	}{
		{
			name:            "a paid id requested keyless is a request defect",
			status:          401,
			body:            `{"error":{"code":"PAID_MODEL_AUTH_REQUIRED","message":"You need to sign in to use this model."},"error_type":"paid_model_auth_required"}`,
			messageContains: "not on the free pool",
			want: gateway.UpstreamError{
				Code: gateway.CodeClient, Status: 401,
			},
		},
		{
			name:            "error.code alone is enough to name it",
			status:          401,
			body:            `{"error":{"code":"PAID_MODEL_AUTH_REQUIRED"}}`,
			messageContains: "not on the free pool",
			want: gateway.UpstreamError{
				Code: gateway.CodeClient, Status: 401,
			},
		},
		{
			name:   "the reshaped class reaches the shared vocabulary",
			status: 403,
			body:   `{"error":{"code":"FreeTierError","message":"nope"}}`,
			want: gateway.UpstreamError{
				Message: "nope",
				Code:    gateway.CodeLaneLocked, Status: 403, Type: "FreeTierError",
			},
		},
		{
			name:   "error_type outranks error.code when the two disagree",
			status: 403,
			body:   `{"error_type":"FreeTierError","error":{"code":"FreeUsageLimitError","message":"m"}}`,
			want: gateway.UpstreamError{
				Message: "m",
				Code:    gateway.CodeLaneLocked, Status: 403, Type: "FreeTierError",
			},
		},
		{
			name:       "a 429 in the reshaped envelope is still the quota",
			status:     429,
			body:       `{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`,
			retryAfter: "30",
			want: gateway.UpstreamError{
				Message: "slow down",
				Code:    gateway.CodeQuota, Status: 429, Type: "rate_limit_exceeded", ProviderRetryAfterMs: 30000,
			},
		},
		{
			name:   "a moderation block is the upstream's answer, not a transport fault",
			status: 500,
			body:   `{"error":{"type":"invalid_request_error","message":"response flagged by our moderation filter"}}`,
			want: gateway.UpstreamError{
				Message: "response flagged by our moderation filter",
				Code:    gateway.CodeClient, Status: 500,
			},
		},
		{
			name:   "a body that is not JSON is kept as the message",
			status: 500,
			body:   "boom",
			want: gateway.UpstreamError{
				Message: "boom",
				Code:    gateway.CodeServer, Status: 500,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := gateway.ClassifyKiloFailure(test.status, []byte(test.body), test.retryAfter)
			if got == nil {
				t.Fatalf("ClassifyKiloFailure(%d, %q, %q) returned nil", test.status, test.body, test.retryAfter)
			}
			want := test.want
			if test.messageContains != "" {
				if !strings.Contains(got.Message, test.messageContains) {
					t.Errorf("message %q does not carry %q", got.Message, test.messageContains)
				}
				want.Message = got.Message
			}
			if *got != want {
				t.Errorf("ClassifyKiloFailure(%d, %q, %q):\n got %+v\nwant %+v", test.status, test.body, test.retryAfter, *got, want)
			}
		})
	}
}

func TestRetryAfterMs(t *testing.T) {
	tests := []struct {
		header string
		want   int
	}{
		{"120", 120000},
		{"0.5", 500},
		{"1e3", 1000000},
		{"  60  ", 60000},
		{"0", 0},
		{"-5", 0},
		{"", 0},
		{"abc", 0},
		{"Wed, 21 Oct 2026 07:28:00 GMT", 0},
		{"Inf", 0},
		{"NaN", 0},
		{"99999999999999999999", 2147483647},
	}
	for _, test := range tests {
		if got := gateway.RetryAfterMs(test.header); got != test.want {
			t.Errorf("RetryAfterMs(%q) = %d, want %d", test.header, got, test.want)
		}
	}
}

func TestStateOf(t *testing.T) {
	tests := []struct {
		name    string
		failure *gateway.UpstreamError
		want    gateway.State
	}{
		{
			name: "no failure at all is not a verdict",
			want: gateway.StateUnknown,
		},
		{
			name:    "a region refusal feeds the region route",
			failure: gateway.ClassifyFailure(403, []byte(`{"error":{"type":"RegionError","message":"This model is not available in your country."}}`), ""),
			want:    gateway.StateRegionBlocked,
		},
		{
			name:    "the quota does not move the model: the next window can answer",
			failure: gateway.ClassifyFailure(429, []byte(`{"error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`), "120"),
			want:    gateway.StateThrottled,
		},
		{
			name:    "a client gate refuses the lane, and does not clear on its own",
			failure: gateway.ClassifyFailure(403, []byte(`{"error":{"type":"FreeTierError","message":"OpenCode's free tier can only be used from within OpenCode."}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			name:    "a refusal that named the model drops it",
			failure: gateway.ClassifyFailure(400, []byte(`{"error":{"type":"ModelError","message":"Model is unavailable."}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			name:    "a 404 for one model no longer in the roster drops it",
			failure: gateway.ClassifyFailure(404, []byte(`{"error":{"message":"No such model: jev-1.13-free"}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			name:    "a 422 for a route that refuses the pair drops it",
			failure: gateway.ClassifyFailure(422, []byte(`{"error":{"message":"unprocessable entity"}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			// The status is the identifier in the body we sent, so the reference
			// reads it as a refusal even when the wording says nothing about the
			// model: a status whose whole meaning is that id.
			name:    "a plain 400 is read as refused, wording or not",
			failure: gateway.ClassifyFailure(400, []byte(`{"error":{"message":"messages: malformed"}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			name:    "an explicit unavailable flag survives the status it arrived under",
			failure: &gateway.UpstreamError{Code: gateway.CodeServer, Message: "Model is unavailable", Status: 503, Unavailable: true},
			want:    gateway.StateUnavailable,
		},
		{
			name:    "the wording alone is enough when there is no status",
			failure: &gateway.UpstreamError{Code: gateway.CodeServer, Message: "no such model: x"},
			want:    gateway.StateUnavailable,
		},
		{
			name:    "and it matches regardless of case",
			failure: &gateway.UpstreamError{Code: gateway.CodeServer, Message: "INVALID MODEL"},
			want:    gateway.StateUnavailable,
		},
		{
			// The boundary that keeps a working model in the picker: every
			// reverse proxy spells a 503 "Service Unavailable", and reading that
			// reason phrase as the gateway naming this model drops it.
			name:    "a 503 reason phrase is not a verdict about the model",
			failure: gateway.ClassifyFailure(503, []byte(`{"error":{"message":"Service Unavailable"}}`), ""),
			want:    gateway.StateUnknown,
		},
		{
			// The other half of that boundary: when the classifier *did* name the
			// model, the mark outranks the status it arrived under.
			name:    "a refusal that named the model is a verdict at any status",
			failure: gateway.ClassifyFailure(500, []byte(`{"error":{"message":"this model is unavailable"}}`), ""),
			want:    gateway.StateUnavailable,
		},
		{
			name:    "nor is it when the failure is an HTML page the proxy sent",
			failure: gateway.ClassifyFailure(403, []byte(wafPage), ""),
			want:    gateway.StateUnknown,
		},
		{
			name:    "a credential refusal says nothing about the model",
			failure: gateway.ClassifyFailure(401, []byte(`{"error":{"type":"authentication_error","message":"invalid api key"}}`), ""),
			want:    gateway.StateUnknown,
		},
		{
			name:    "a transport failure is no answer at all",
			failure: gateway.ClassifyStreamFailure(errors.New("read tcp: connection reset by peer"), false),
			want:    gateway.StateUnknown,
		},
		{
			name:    "an abort is not a verdict",
			failure: gateway.NewAborted(),
			want:    gateway.StateUnknown,
		},
		{
			name:    "a timeout is not a verdict either",
			failure: gateway.NewTimeout("upstream stream idle past its deadline"),
			want:    gateway.StateUnknown,
		},
		{
			name:    "nor is an empty response",
			failure: gateway.NewEmptyBody(),
			want:    gateway.StateUnknown,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := gateway.StateOf(test.failure); got != test.want {
				t.Errorf("StateOf(%+v) = %q, want %q", test.failure, got, test.want)
			}
		})
	}
}

func TestClassifyStreamFailure(t *testing.T) {
	quota := gateway.ClassifyFailure(429, []byte(`{"error":{"message":"rate limit exceeded"}}`), "60")

	through := gateway.ClassifyStreamFailure(quota, false)
	if through != quota {
		t.Errorf("an already-classified failure was re-read: %+v", through)
	}
	wrapped := gateway.ClassifyStreamFailure(fmt.Errorf("relay: %w", quota), true)
	if wrapped != quota {
		t.Errorf("a wrapped classified failure was re-read as %+v", wrapped)
	}

	tests := []struct {
		name     string
		err      error
		aborted  bool
		wantCode gateway.ErrorCode
		contains string
	}{
		{name: "an aborted turn is not a transport fault", err: errors.New("boom"), aborted: true, wantCode: gateway.CodeAborted, contains: "request aborted"},
		{name: "a cancelled context reads the same way", err: context.Canceled, wantCode: gateway.CodeAborted, contains: "request aborted"},
		{name: "anything else is the transport hop", err: errors.New("read tcp 10.0.0.1:443: connection reset by peer"), wantCode: gateway.CodeTransport, contains: "connection reset by peer"},
		{name: "a missing error is still the transport hop", err: nil, wantCode: gateway.CodeTransport, contains: "stream read failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := gateway.ClassifyStreamFailure(test.err, test.aborted)
			if got.Code != test.wantCode {
				t.Errorf("code = %q, want %q", got.Code, test.wantCode)
			}
			if !strings.Contains(got.Message, test.contains) {
				t.Errorf("message %q does not carry %q", got.Message, test.contains)
			}
			if got.Status != 0 {
				t.Errorf("a read-path failure carries no status, got %d", got.Status)
			}
		})
	}
}

func TestReadPathFailuresCarryTheirCodes(t *testing.T) {
	tests := []struct {
		name    string
		failure *gateway.UpstreamError
		want    gateway.ErrorCode
	}{
		{name: "aborted", failure: gateway.NewAborted(), want: gateway.CodeAborted},
		{name: "timeout", failure: gateway.NewTimeout("upstream sent no bytes before its deadline"), want: gateway.CodeTimeout},
		{name: "empty body", failure: gateway.NewEmptyBody(), want: gateway.CodeEmpty},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.failure.Code != test.want {
				t.Errorf("code = %q, want %q", test.failure.Code, test.want)
			}
			if test.failure.Status != 0 {
				t.Errorf("status = %d, want no status", test.failure.Status)
			}
		})
	}
	if got, want := gateway.NewAborted().Error(), "ABORTED: request aborted"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got, want := gateway.ClassifyFailure(429, nil, "60").Error(), "RATE_LIMIT: upstream HTTP 429 (HTTP 429)"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestNewAvailabilityRecord(t *testing.T) {
	short := gateway.NewAvailabilityRecord(gateway.StateAvailable, "ok", 12, 340, 1750000000000)
	want := gateway.AvailabilityRecord{State: gateway.StateAvailable, Detail: "ok", TTFTMs: 12, LatencyMs: 340, At: 1750000000000}
	if short != want {
		t.Errorf("record = %+v, want %+v", short, want)
	}

	for _, size := range []int{199, 200, 201, 250, 4000} {
		detail := strings.Repeat("x", size)
		got := gateway.NewAvailabilityRecord(gateway.StateUnavailable, detail, 0, 5, 1)
		wantLen := size
		if wantLen > gateway.DetailMaxLen {
			wantLen = gateway.DetailMaxLen
		}
		if len(got.Detail) != wantLen {
			t.Errorf("detail of %d chars was kept as %d, want %d", size, len(got.Detail), wantLen)
		}
		if got.Detail != detail[:wantLen] {
			t.Errorf("detail of %d chars was not kept from the front", size)
		}
	}

	// A detail is the lane's own words, and those may be multi-byte: the cut is
	// on characters, not bytes, so it never leaves half a character behind.
	multibyte := strings.Repeat("é", 250)
	got := gateway.NewAvailabilityRecord(gateway.StateUnavailable, multibyte, 0, 5, 1)
	if count := utf8.RuneCountInString(got.Detail); count != gateway.DetailMaxLen {
		t.Errorf("multibyte detail kept %d runes, want %d", count, gateway.DetailMaxLen)
	}
	if !utf8.ValidString(got.Detail) || got.Detail != strings.Repeat("é", gateway.DetailMaxLen) {
		t.Errorf("multibyte detail was cut mid-character: %q", got.Detail)
	}
}

func TestRefusedAll(t *testing.T) {
	entries := []gateway.CatalogEntry{{ID: "a-free"}, {ID: "b-free"}, {ID: "kilo-row", Channel: true}}
	tests := []struct {
		name    string
		entries []gateway.CatalogEntry
		results map[string]gateway.AvailabilityRecord
		want    bool
	}{
		{
			name:    "an empty round learned nothing",
			entries: nil,
			want:    false,
		},
		{
			name:    "a catalog with nothing probeable is not all refused",
			entries: []gateway.CatalogEntry{{ID: "kilo-row", Channel: true}},
			results: map[string]gateway.AvailabilityRecord{"kilo-row": {State: gateway.StateUnavailable}},
			want:    false,
		},
		{
			name:    "every probeable row refused is the guard",
			entries: entries,
			results: map[string]gateway.AvailabilityRecord{
				"a-free":   {State: gateway.StateUnavailable},
				"b-free":   {State: gateway.StateUnavailable},
				"kilo-row": {State: gateway.StateAvailable},
			},
			want: true,
		},
		{
			name:    "one row that answered is not all refused",
			entries: entries,
			results: map[string]gateway.AvailabilityRecord{
				"a-free": {State: gateway.StateUnavailable},
				"b-free": {State: gateway.StateThrottled},
			},
			want: false,
		},
		{
			name:    "a row with no verdict at all is not all refused",
			entries: entries,
			results: map[string]gateway.AvailabilityRecord{"a-free": {State: gateway.StateUnavailable}},
			want:    false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := gateway.RefusedAll(test.entries, test.results); got != test.want {
				t.Errorf("RefusedAll = %t, want %t", got, test.want)
			}
		})
	}
}

func TestComputeMembership(t *testing.T) {
	// The fresh-install shape: an absorbed channel row beside the probeable
	// free-lane models, and one model the listing just added, which has no
	// verdict at all yet.
	entries := []gateway.CatalogEntry{
		{ID: "mimo-free"},
		{ID: "refused-free"},
		{ID: "region-free"},
		{ID: "throttled-free"},
		{ID: "unprobed-free"},
		{ID: "kilo-row", Channel: true},
	}
	results := map[string]gateway.AvailabilityRecord{
		"mimo-free":      {State: gateway.StateAvailable},
		"refused-free":   {State: gateway.StateUnavailable},
		"region-free":    {State: gateway.StateRegionBlocked},
		"throttled-free": {State: gateway.StateThrottled},
		"kilo-row":       {State: gateway.StateUnavailable},
	}

	tests := []struct {
		name         string
		entries      []gateway.CatalogEntry
		results      map[string]gateway.AvailabilityRecord
		exposeRegion bool
		want         gateway.Membership
	}{
		{
			name:         "only a refusal is dropped, and region-gated models move aside",
			entries:      entries,
			results:      results,
			exposeRegion: true,
			want: gateway.Membership{
				Main:   []string{"mimo-free", "throttled-free", "unprobed-free"},
				Region: []string{"region-free"},
			},
		},
		{
			name:         "withholding the region models hides them rather than breaking them",
			entries:      entries,
			results:      results,
			exposeRegion: false,
			want: gateway.Membership{
				Main: []string{"mimo-free", "throttled-free", "unprobed-free"},
			},
		},
		{
			name: "a lane-wide refusal never empties the picker",
			entries: []gateway.CatalogEntry{
				{ID: "a-free"}, {ID: "b-free"}, {ID: "kilo-row", Channel: true},
			},
			results: map[string]gateway.AvailabilityRecord{
				"a-free":   {State: gateway.StateUnavailable},
				"b-free":   {State: gateway.StateUnavailable},
				"kilo-row": {State: gateway.StateUnavailable},
			},
			exposeRegion: true,
			want: gateway.Membership{
				Main: []string{"a-free", "b-free", "kilo-row"},
			},
		},
		{
			name:    "a region row is not a refusal, so it never trips the guard",
			entries: []gateway.CatalogEntry{{ID: "a-free"}, {ID: "region-free"}},
			results: map[string]gateway.AvailabilityRecord{
				"a-free":      {State: gateway.StateUnavailable},
				"region-free": {State: gateway.StateRegionBlocked},
			},
			exposeRegion: true,
			want: gateway.Membership{
				Region: []string{"region-free"},
			},
		},
		{
			name:         "an empty catalog advertises nothing",
			entries:      nil,
			exposeRegion: true,
			want:         gateway.Membership{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := gateway.ComputeMembership(test.entries, test.results, test.exposeRegion)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("ComputeMembership:\n got %+v\nwant %+v", got, test.want)
			}
		})
	}
}

func TestCatalogOrFallback(t *testing.T) {
	cached := []string{"a-free", "b-free"}
	if got := gateway.CatalogOrFallback([]string{"fresh-free"}, cached); !reflect.DeepEqual(got, []string{"fresh-free"}) {
		t.Errorf("a listing that produced ids = %v", got)
	}
	if got := gateway.CatalogOrFallback(nil, cached); !reflect.DeepEqual(got, cached) {
		t.Errorf("a failed listing = %v, want the cached catalog %v", got, cached)
	}
	if got := gateway.CatalogOrFallback([]string{}, cached); !reflect.DeepEqual(got, cached) {
		t.Errorf("an empty listing = %v, want the cached catalog %v", got, cached)
	}
	if got := gateway.CatalogOrFallback(nil, nil); got != nil {
		t.Errorf("a failed listing with no fallback = %v, want nothing", got)
	}
}
