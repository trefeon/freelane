// Ported from dsh-our-free-model (MIT © 2026 Ebony-Vinyl) — https://github.com/Ebony-Vinyl/dsh-our-free-model
//
// The availability/refusal taxonomy: one failure vocabulary for the lane
// relay (src/http.js — CODE and classifyFailure), the probe's verdict
// aggregation (src/probe.js — STATE and stateOf), the per-model availability
// record and the picker's membership rule (src/core/runtime.js), and the Kilo
// lane's envelope reshape (src/kilo.js — classifyKilo).
//
// Three refusals are operationally distinct and the taxonomy keeps them apart,
// because they need different handling:
//
//   - REGION_BLOCKED — the model exists but this egress country is excluded.
//     Not a credential or capacity problem, and it clears the moment the
//     egress changes, so it moves the model to the region route instead of
//     feeding a retry.
//   - RATE_LIMIT — the per-session quota is spent; retrying with a fresh
//     session makes it worse, which is why the session id stays stable.
//   - LANE_LOCKED — the gateway judged *this client* and refused the whole
//     lane. Not a credential, not a model, and not retryable: no credential
//     change alters it. Unlike a 5xx it does not clear on its own.
//
// Everything in this file is pure: no network, no timers, no clock. The probe
// loop that spends requests to fill these records in is a later slice.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// ErrorCode is the harness-neutral failure vocabulary one refusal is filed
// under. The values are the reference's own CODE strings, so a ported ledger
// or log line keeps reading the same.
type ErrorCode string

const (
	// CodeRegion is a model that exists but whose egress country is excluded.
	CodeRegion ErrorCode = "REGION_BLOCKED"
	// CodeQuota is the per-session quota being spent.
	CodeQuota ErrorCode = "RATE_LIMIT"
	// CodeCredential is a dead or wrong credential.
	CodeCredential ErrorCode = "INVALID_CREDENTIAL"
	// CodeAuthorization is the co-paid lane's per-user gate (GitHub login +
	// star): the credential store is fine and the endpoint is reachable, this
	// install just has not been authorized yet. Its own code keeps it out of
	// CodeCredential, so a refusal neither wipes the cached roster nor sends
	// anyone chasing a re-install.
	CodeAuthorization ErrorCode = "AUTHORIZATION_REQUIRED"
	// CodeLaneLocked is the free lane's client gate: the gateway judged this
	// client and refused the whole lane. Not a credential, not a model, not
	// retryable — a refusal this install cannot retry away.
	CodeLaneLocked ErrorCode = "LANE_LOCKED"
	// CodeTransport is the hop that mangled the request, or a socket-level
	// failure.
	CodeTransport ErrorCode = "TRANSPORT"
	// CodeTimeout is a deadline in the read path.
	CodeTimeout ErrorCode = "TIMEOUT"
	// CodeServer is the gateway's own trouble. Retryable: the identical body
	// may answer differently.
	CodeServer ErrorCode = "SERVER"
	// CodeClient is the request's own fault. Replaying the identical body
	// reproduces the identical refusal, so it stays outside the retryable set.
	CodeClient ErrorCode = "CLIENT_ERROR"
	// CodeEmpty is a response with no body at all.
	CodeEmpty ErrorCode = "EMPTY_RESPONSE"
	// CodeAborted is a caller-cancelled turn.
	CodeAborted ErrorCode = "ABORTED"
)

// UpstreamError is one classified refusal.
type UpstreamError struct {
	// Message is what the lane said, or the classifier's own reduction of the
	// body when it was not a JSON envelope.
	Message string
	// Code is the taxonomy bucket.
	Code ErrorCode
	// Status is the HTTP status the lane answered with. 0 means the failure
	// carried no status at all — a transport error, an abort, a stream that
	// died before any header — which every status-based rule must read as "no
	// answer was received".
	Status int
	// Type is the upstream's own machine-readable discriminator, when it sent
	// one.
	Type string
	// ProviderRetryAfterMs is the reset the upstream itself reported, from the
	// Retry-After header. 0 means it reported none.
	ProviderRetryAfterMs int
	// SignatureRejected marks the 401/403 signature refusal, where the bytes
	// the gateway received differed from the bytes that were signed and the
	// credential itself is fine.
	SignatureRejected bool
	// Reason is the authorization gate's own reason code.
	Reason string
	// Unavailable marks a refusal that named this model as one the gateway
	// will not route.
	Unavailable bool
}

func (e *UpstreamError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Status != 0 {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Code, e.Message, e.Status)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

const (
	// htmlPageDetail is what the front proxy's HTML error page is reported as.
	// The status alone misfiles it — a WAF's 403 is not a bad credential and
	// its 413 is not a request the user can fix by re-sending — and the markup
	// buries the one useful fact.
	htmlPageDetail = "the gateway's front proxy answered HTTP %d with an HTML error page — usually a WAF or body-size limit in front of the gateway, not your credentials; if this hit a long conversation, its request size is the likely trigger"
	// htmlPageMarker is the one-line reduction a caller may hand over instead
	// of the raw page.
	htmlPageMarker = "with an HTML error page"
	// signatureDetail names the hop that mangled the request: the gateway
	// rejects a signature only when the bytes it received differ from the
	// bytes that were signed (a local proxy plugin rewriting the body after
	// signing is the usual cause), so this is neither a credential problem nor
	// retryable territory — same body, same rewrite, same refusal.
	signatureDetail = "the gateway rejected the request signature — the request body was modified in transit; if a local proxy plugin (e.g. billion-context) is installed, disable it for this lane or enable its passthrough for signed requests"
	// paidModelDetail is the Kilo lane's paid-id refusal: the caller picked a
	// model this lane does not serve, which is a request defect rather than a
	// broken credential store.
	paidModelDetail = "this model is not on the free pool: it needs a Kilo account, so it is not served by this channel"
	// bodyHeadLen is how much of a non-JSON body is kept as the message.
	bodyHeadLen = 300
)

// ClassifyFailure turns one lane's refusal into a classified failure: the HTTP
// status the lane answered with, the response body (a JSON error envelope, or
// the raw text a front proxy sent), and the Retry-After header value.
//
// The gateway reports a refusal as a JSON error envelope whose type is the
// machine-readable discriminator; a body that is not JSON is a front proxy's
// HTML error page or a bare line of text and is kept as the message, so the
// HTML rules below can see it.
func ClassifyFailure(status int, body []byte, retryAfterHeader string) *UpstreamError {
	return classifyFailure(status, payloadOf(body), RetryAfterMs(retryAfterHeader))
}

// ClassifyKiloFailure is ClassifyFailure for the Kilo lane's envelope.
//
// That envelope names its class twice — error.code inside the error object and
// error_type beside it — while the shared classifier reads error.type, so the
// envelope is reshaped onto that vocabulary first. Two of the lane's own codes
// deserve better than a bare status: a paid id requested keyless is the caller
// picking a model this lane does not serve, and an explicit moderation block is
// the upstream's answer, not a transport fault.
func ClassifyKiloFailure(status int, body []byte, retryAfterHeader string) *UpstreamError {
	payload := payloadOf(body)
	discriminator := kiloDiscriminator(payload)
	shapedError := map[string]any{}
	shaped := map[string]any{"error": shapedError}
	if nested, ok := payload["error"].(map[string]any); ok {
		for key, value := range nested {
			shapedError[key] = value
		}
	}
	if discriminator != "" {
		shapedError["type"] = discriminator
	}
	if strings.Contains(strings.ToLower(discriminator), "paid_model_auth_required") {
		return &UpstreamError{Message: paidModelDetail, Code: CodeClient, Status: status}
	}
	failure := classifyFailure(status, shaped, RetryAfterMs(retryAfterHeader))
	if containsAny(strings.ToLower(failure.Message), "moderation", "flagged", "filtered") {
		return &UpstreamError{Message: failure.Message, Code: CodeClient, Status: status}
	}
	return failure
}

// ClassifyStreamFailure maps one error from the streaming read path onto the
// vocabulary: a failure this package already classified passes through, an
// aborted turn reads as ABORTED (a cancelled turn is not a retryable transport
// fault — the reference's own history has the harness reporting one as
// TRANSPORT, which a router would then retry), and anything else is TRANSPORT.
func ClassifyStreamFailure(err error, aborted bool) *UpstreamError {
	var classified *UpstreamError
	if errors.As(err, &classified) {
		return classified
	}
	if aborted || errors.Is(err, context.Canceled) {
		return NewAborted()
	}
	return &UpstreamError{Message: fmt.Sprintf("upstream stream read failed: %s", err), Code: CodeTransport}
}

// NewAborted is the refusal a turn the caller cancelled raises.
func NewAborted() *UpstreamError {
	return &UpstreamError{Message: "request aborted", Code: CodeAborted}
}

// NewTimeout is the refusal a read-path deadline raises: no bytes before the
// head deadline, or a stream gone idle past its own.
func NewTimeout(message string) *UpstreamError {
	return &UpstreamError{Message: message, Code: CodeTimeout}
}

// NewEmptyBody is the refusal a response with nothing in it raises.
func NewEmptyBody() *UpstreamError {
	return &UpstreamError{Message: "upstream returned no body", Code: CodeEmpty}
}

// RetryAfterMs parses a Retry-After header into milliseconds. Only a positive
// number of seconds counts; the date form (and anything else) is "no report".
//
// Deviation: a reported reset beyond ~24 days is clamped rather than converted,
// because the conversion of a larger float is undefined in Go and no caller can
// act on such a window anyway.
func RetryAfterMs(header string) int {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return 0
	}
	if ms := seconds * 1000; ms > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(seconds * 1000)
}

// classifyFailure is the shared reading of one already-parsed envelope.
func classifyFailure(status int, payload map[string]any, retryAfterMs int) *UpstreamError {
	failure := errorOf(payload)
	typ, _ := failure["type"].(string)
	raw, isText := failure["message"].(string)
	if !isText {
		raw = fmt.Sprintf("upstream HTTP %d", status)
	}
	rawHTML := looksLikeHTMLPage(raw)
	isHTMLPage := rawHTML || strings.Contains(raw, htmlPageMarker)
	message := raw
	if rawHTML {
		message = fmt.Sprintf(htmlPageDetail, status)
	}
	flat := strings.ToLower(message)
	if typ == "RegionError" || containsAny(flat, "not available in your country", "region") {
		return &UpstreamError{Message: message, Code: CodeRegion, Status: status, Type: typ}
	}
	if status == http.StatusTooManyRequests || typ == "FreeUsageLimitError" || containsAny(flat, "usage limit", "rate limit") {
		return &UpstreamError{Message: message, Code: CodeQuota, Status: status, Type: typ, ProviderRetryAfterMs: retryAfterMs}
	}
	if (status == http.StatusUnauthorized || status == http.StatusForbidden) && containsAny(flat, "signature rejected", "signature mismatch") {
		return &UpstreamError{Message: signatureDetail, Code: CodeTransport, Status: status, Type: typ, SignatureRejected: true}
	}
	if typ == "AuthorizationRequired" || strings.Contains(raw, "需要 GitHub 授权") || strings.Contains(raw, "GitHub 授权无效") {
		reason, _ := failure["reason"].(string)
		return &UpstreamError{Message: message, Code: CodeAuthorization, Status: status, Type: typ, Reason: reason}
	}
	if typ == "FreeTierError" || containsAny(flat, "free tier can only be used from within") {
		return &UpstreamError{Message: message, Code: CodeLaneLocked, Status: status, Type: typ}
	}
	// An HTML page at 401/403 is the front proxy speaking, not the credential
	// store: users must not be sent re-logging for a WAF refusal.
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		code := CodeCredential
		if isHTMLPage {
			code = CodeClient
		}
		return &UpstreamError{Message: message, Code: code, Status: status, Type: typ}
	}
	if typ == "ModelError" || containsAny(flat, "model is unavailable", "not supported") {
		return &UpstreamError{Message: message, Code: CodeServer, Status: status, Type: typ, Unavailable: true}
	}
	// 4xx is the request's own fault, so SERVER (retryable) must not be its
	// fallback. 408 and 425 are the carve-out: they name the gateway's own
	// timing trouble, and a re-send can answer differently. A failure with no
	// status at all falls through to SERVER below.
	if status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooEarly {
		return &UpstreamError{Message: message, Code: CodeClient, Status: status, Type: typ}
	}
	return &UpstreamError{Message: message, Code: CodeServer, Status: status, Type: typ}
}

// payloadOf parses a response body into the envelope the classifier reads. A
// body that is not a JSON object — a front proxy's HTML page, a bare line of
// text — is kept as the message (truncated), and an empty one reads as no
// payload at all.
func payloadOf(body []byte) map[string]any {
	if len(body) == 0 {
		return nil
	}
	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		text := truncateRunes(string(body), bodyHeadLen)
		if text == "" {
			return nil
		}
		return map[string]any{"error": map[string]any{"message": text}}
	}
	envelope, _ := parsed.(map[string]any)
	return envelope
}

// errorOf is the envelope's error object: the nested `error` when it is an
// object, else the payload itself, which is how the lane answers for some
// refusals. A non-object `error` carries no type and no message at all.
func errorOf(payload map[string]any) map[string]any {
	if payload == nil {
		return nil
	}
	if nested, ok := payload["error"].(map[string]any); ok {
		return nested
	}
	if payload["error"] == nil {
		return payload
	}
	return nil
}

// kiloDiscriminator reads the class the Kilo envelope names, from either of
// the two places it names it in.
func kiloDiscriminator(payload map[string]any) string {
	if value, ok := payload["error_type"]; ok && value != nil {
		return textOf(value)
	}
	nested, _ := payload["error"].(map[string]any)
	if value, ok := nested["code"]; ok && value != nil {
		return textOf(value)
	}
	if value, ok := nested["type"]; ok && value != nil {
		return textOf(value)
	}
	return ""
}

// textOf is String(v) for the values a JSON envelope can carry.
func textOf(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

// looksLikeHTMLPage reports whether the body opens like a whole HTML document.
//
// Deviation: the reference's \s also covers vertical tab and the Unicode
// spaces, which Go's does not. A body differing only there is not an error page
// in practice; vertical tab is kept here.
func looksLikeHTMLPage(raw string) bool {
	head := strings.TrimLeft(raw, " \t\n\r\f\v")
	if !strings.HasPrefix(head, "<") {
		return false
	}
	rest := head[1:]
	lowered := strings.ToLower(rest)
	if strings.HasPrefix(lowered, "!doctype") {
		return true
	}
	if !strings.HasPrefix(lowered, "html") {
		return false
	}
	tail := rest[4:]
	if tail == "" {
		return false
	}
	return tail[0] == '>' || strings.ContainsRune(" \t\n\r\f\v", rune(tail[0]))
}

// containsAny reports whether the (lowercase) text carries any of the
// lowercase needles. Every text rule in the reference is an alternation of
// case-insensitive substrings, so a substring search is its whole meaning:
// note that the region rule matches the bare word "region" anywhere, which is
// the reference's own reading.
func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

// truncateRunes keeps the first max runes of a string.
//
// Deviation: the reference slices UTF-16 code units, so a body or detail
// ending exactly on an astral character is cut mid-pair there and kept whole
// here. Rune counting is what the caller wanted either way.
func truncateRunes(text string, max int) string {
	count := 0
	for index := range text {
		if count == max {
			return text[:index]
		}
		count++
	}
	return text
}

// State is one probe verdict: what an availability round learned about a
// model, and how the picker reads it.
type State string

const (
	StateAvailable     State = "available"
	StateRegionBlocked State = "region-blocked"
	StateUnavailable   State = "unavailable"
	StateThrottled     State = "throttled"
	StateUnknown       State = "unknown"
)

// routingRefusal is the status set whose whole meaning is the identifier in the
// body we sent: 400 for a model the lane rejects, 404 for one it no longer has,
// 422 for a route that refuses the pair. Those read as unavailable and the
// picker drops the model.
var routingRefusal = map[int]bool{http.StatusBadRequest: true, http.StatusNotFound: true, http.StatusUnprocessableEntity: true}

// StateOf maps one probe failure onto a verdict.
//
// The line that matters is whether the gateway *named this model as something
// it will not route*, and everything else must not move the model:
//
//   - 5xx, including 503, is the gateway's own trouble — the single most common
//     thing an overloaded pooled account says — and its *words* must not be
//     read as a verdict either: a reverse proxy answers a 503 with the reason
//     phrase "Service Unavailable", and matching that text takes a working
//     model out of the picker.
//   - 401/403 is the credential, 408/425/429 is capacity or transport: the next
//     window can answer.
//   - a failure with no status at all (transport, abort, timeout, a stream that
//     died before any header) means no answer was received.
//
// The asymmetry is deliberate: a stale entry in the picker costs the user one
// failed turn they can retry, while a model that vanished on a hiccup costs the
// reprobe-then-wait cycle the user has no visibility into.
func StateOf(err *UpstreamError) State {
	if err == nil {
		return StateUnknown
	}
	switch err.Code {
	case CodeRegion:
		return StateRegionBlocked
	case CodeQuota:
		return StateThrottled
	case CodeLaneLocked:
		// The client gate refuses the lane, not the model — but unlike a 5xx it
		// does not clear on its own, so a model that can only fail reads with
		// the verdict the picker already treats as "the gateway will not route
		// this". The whole-round guard in ComputeMembership still keeps every
		// model visible when the lock takes the entire lane.
		return StateUnavailable
	}
	// The message match is a fallback for a refusal the classifier did not name
	// ("no such model", "unknown model"), so it may only speak when the status
	// did not already answer on the gateway's behalf.
	gatewayTrouble := err.Status >= http.StatusInternalServerError
	named := err.Unavailable || (!gatewayTrouble &&
		containsAny(strings.ToLower(err.Message), "unavailable", "not supported", "no such model", "unknown model", "invalid model"))
	if named {
		return StateUnavailable
	}
	if routingRefusal[err.Status] {
		return StateUnavailable
	}
	return StateUnknown
}

// AvailabilityRecord is one model's verdict as the availability store keeps it.
//
// TTFTMs is 0 when no first token was timed; LatencyMs is the whole probe;
// both are milliseconds relative to the probe's start and At is the wall clock
// the verdict was recorded at.
type AvailabilityRecord struct {
	State     State
	Detail    string
	TTFTMs    int64
	LatencyMs int64
	At        int64
}

// DetailMaxLen is how much of the lane's own words the store keeps: enough for
// the settings page to show the reason, short enough that the store does not
// grow without bound.
const DetailMaxLen = 200

// NewAvailabilityRecord builds the record an availability round stores for one
// model, keeping at most DetailMaxLen runes of the lane's own words.
func NewAvailabilityRecord(state State, detail string, ttftMs, latencyMs, at int64) AvailabilityRecord {
	return AvailabilityRecord{
		State:     state,
		Detail:    truncateRunes(detail, DetailMaxLen),
		TTFTMs:    ttftMs,
		LatencyMs: latencyMs,
		At:        at,
	}
}

// CatalogEntry is the minimum the picker's membership rule needs about one
// catalog row: its id, and whether it is an absorbed channel rather than a
// probeable free-lane model.
type CatalogEntry struct {
	ID string
	// Channel marks a row that answered from another gateway. Its health is
	// its own listing's, never a free-lane probe's, so it must not decide the
	// refused-all guard.
	Channel bool
}

// RefusedAll reports whether every probeable row of the catalog was refused
// this round. A catalog with nothing probeable is not "all refused": an empty
// round learned nothing.
func RefusedAll(entries []CatalogEntry, results map[string]AvailabilityRecord) bool {
	probeable := 0
	for _, entry := range entries {
		if entry.Channel {
			continue
		}
		probeable++
		if results[entry.ID].State != StateUnavailable {
			return false
		}
	}
	return probeable > 0
}

// Membership is the picker's view of the catalog: which ids each position
// advertises. A position with no ids is omitted, so an empty Membership is
// "nothing to advertise".
type Membership struct {
	// Main carries every id that is not region-blocked, including the ones
	// with no verdict at all — a fresh install and a model the listing just
	// added are "not knowing", which is not the same as "refused".
	Main []string
	// Region carries the region-blocked ids, when the caller exposes them.
	Region []string
}

// ComputeMembership decides what the picker advertises.
//
// Only StateUnavailable is dropped: a region-blocked model moves to the region
// position, and a throttled, unknown or never-probed one stays on the main
// position because nothing in the round said it is unroutable.
//
// The refused-all guard is the whole-round correction: when every probeable row
// was refused, the lane is down or locked and the refusals are not verdicts
// about the models, so the whole catalog stays advertised. A stale row costs
// one failed turn the user can retry; emptying the picker costs them every
// model.
//
// exposeRegion is the resolved setting (the reference's default is to expose
// them): withheld, the region-blocked ids are dropped rather than listed as
// broken.
func ComputeMembership(entries []CatalogEntry, results map[string]AvailabilityRecord, exposeRegion bool) Membership {
	state := func(entry CatalogEntry) State { return results[entry.ID].State }
	usable := entries
	if !RefusedAll(entries, results) {
		kept := make([]CatalogEntry, 0, len(entries))
		for _, entry := range entries {
			if state(entry) != StateUnavailable {
				kept = append(kept, entry)
			}
		}
		usable = kept
	}
	var membership Membership
	for _, entry := range usable {
		if state(entry) == StateRegionBlocked {
			if exposeRegion {
				membership.Region = append(membership.Region, entry.ID)
			}
			continue
		}
		membership.Main = append(membership.Main, entry.ID)
	}
	return membership
}

// CatalogOrFallback keeps a failed listing from emptying the picker: the ids a
// refresh produced, or the catalog that was already there — the previous cached
// roster, or the built-in fallback on a cold start — when it produced none.
func CatalogOrFallback(rebuilt, fallback []string) []string {
	if len(rebuilt) > 0 {
		return rebuilt
	}
	return fallback
}
