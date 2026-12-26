package lanewire

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxBodySnippet bounds what a refusal carries into a log line or an error
// body. A lane can return a megabyte of prose; none of it is worth keeping.
const maxBodySnippet = 512

// maxRetryAfter bounds a lane-supplied backoff hint. A free lane that grows
// its Retry-After without limit must not be able to park a client turn for an
// hour off one header.
const maxRetryAfter = 5 * time.Minute

// Classify turns one upstream answer into a verdict. The rules are ordered so
// that no two verdicts can both match:
//
//  0. status >= 500 (and a transport failure, status 0) short-circuits EVERY
//     body match. This is not caution: a reverse proxy answers 503 with the
//     reason phrase "Service Unavailable", and matching that text took a
//     working model out of a picker.
//  1. 429, a sub-500 body in quota vocabulary, or a 402 carrying a
//     Retry-After is throttled. (Pollinations Classic answers 402 FREE_LIMIT
//     with Retry-After when its per-network pacing window is full.)
//  2. 401/403/407 is a credential demand — about the client, not the model.
//  3. 400/404/422 is decided by the body: region, then moderation, then the
//     status-is-the-verdict default of model-unavailable.
//  4. any other 4xx is a refused request shape.
//
// Every message match is therefore guarded by status < 500, which is the
// invariant runbook §6 asks to be pinned by tests.
func Classify(status int, header http.Header, body []byte, lane, model string) *Error {
	err := &Error{
		Status: status,
		Code:   bodyCode(body),
		Body:   snippet(body),
		Lane:   lane,
		Model:  model,
	}
	text := err.Code + " " + strings.ToLower(err.Body)

	if status >= 500 || status == 0 {
		err.Kind = ErrUpstream
		if status > 0 {
			err.RetryAfter = retryAfter(header)
		}
		return err
	}
	retry := retryAfter(header)
	if status == http.StatusTooManyRequests ||
		(status < 500 && matchesAny(text, rateVocabulary)) ||
		(status == http.StatusPaymentRequired && retry > 0) {
		err.Kind = ErrRateLimited
		err.RetryAfter = retry
		return err
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusProxyAuthRequired:
		err.Kind = ErrCredentialRequired
		return err
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
		// The three statuses whose verdict is about the identifier. Region and
		// moderation carve out of that set and only within it: a region phrase
		// on a 500 is never a region block.
		if matchesAny(text, regionVocabulary) {
			err.Kind = ErrRegionBlocked
			return err
		}
		if matchesAny(text, moderationVocabulary) {
			err.Kind = ErrContentRefused
			return err
		}
		err.Kind = ErrModelUnavailable
		return err
	}
	err.Kind = ErrRequestRefused
	return err
}

// The vocabularies are deliberately narrow. A loose list is how a healthy
// lane gets mislabelled: every phrase here had to survive the question "could
// a working lane emit this on a non-5xx answer?", and the answer had to be
// no. "overloaded", "temporarily unavailable" and "try again later" are
// deliberately absent — they are 5xx language.
var (
	// Quota vocabulary.
	rateVocabulary = []string{
		"rate limit", "rate_limit", "ratelimit", "too many requests",
		"quota", "insufficient_quota", "usage limit", "usage_limit",
		"resource_exhausted", "requests per minute",
	}
	// Region vocabulary.
	regionVocabulary = []string{
		"region", "not available in your country", "country",
		"geo", "unsupported location", "location is not supported",
		"not supported in your location",
	}
	// Moderation vocabulary.
	moderationVocabulary = []string{
		"moderation", "moderated", "flagged", "filtered",
		"content policy", "safety policy", "usage policy",
	}
)

func matchesAny(text string, vocabulary []string) bool {
	for _, v := range vocabulary {
		if strings.Contains(text, v) {
			return true
		}
	}
	return false
}

// bodyCode pulls the upstream's machine code out of the shapes keyless lanes
// actually return: the OpenAI envelope (`error.code`, `error.type`), Kilo's
// flat `error_type`, or a top-level `code`.
func bodyCode(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var envelope struct {
		Code      string `json:"code"`
		ErrorType string `json:"error_type"`
		Error     struct {
			Code string `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return ""
	}
	for _, c := range []string{envelope.Error.Code, envelope.ErrorType, envelope.Error.Type, envelope.Code} {
		if c != "" {
			return c
		}
	}
	return ""
}

// retryAfter reads the lane's backoff hint, accepting both the delta-seconds
// and the HTTP-date form, and clamping it.
func retryAfter(header http.Header) time.Duration {
	if header == nil {
		return 0
	}
	raw := strings.TrimSpace(header.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if when, err := http.ParseTime(raw); err == nil {
		d := time.Until(when)
		if d <= 0 {
			return 0
		}
		return min(d, maxRetryAfter)
	}
	return 0
}

// snippet collapses a body to one bounded line so a refusal can ride a log
// line or an error body without dragging a stack trace along.
func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxBodySnippet {
		return s[:maxBodySnippet] + "…"
	}
	return s
}

// streamFrameError inspects one SSE `data:` payload and classifies an error
// envelope delivered inside a 200 stream. A stream that opens with an error
// frame produced no content, so the verdict is ErrUpstream — never "model
// unavailable", because the turn never started (runbook §6).
//
// Only the envelope shapes count. Matching the quota/region/moderation
// vocabulary here would let ordinary content that happens to contain one of
// those words turn a healthy turn into a refusal, and this check runs before
// any content delta exists.
func streamFrameError(payload []byte, lane, model string) *Error {
	if !isErrorFrame(payload) {
		return nil
	}
	return &Error{
		Kind:     ErrUpstream,
		Code:     bodyCode(payload),
		Body:     snippet(payload),
		Lane:     lane,
		Model:    model,
		InStream: true,
	}
}

func isErrorFrame(payload []byte) bool {
	return bytes.Contains(payload, []byte(`"error"`)) ||
		bytes.Contains(payload, []byte(`"error_type"`))
}
