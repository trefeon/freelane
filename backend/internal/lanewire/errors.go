// Package lanewire is the per-lane HTTP transport: header assembly, request
// build, the SSE read, and the refusal classification for one keyless
// upstream. It is the sibling of backend/internal/upstream (which speaks the
// account-authenticated codebuff wire for a single pooled token) and shares
// its shape without sharing its credential model: a lane client never holds
// a token and never sends an Authorization header.
//
// It knows the lane table (backend/internal/lanes) and nothing else — no
// pool, no session, no server. That is what makes a lane provably keyless:
// there is no field in this package a credential could be stored in.
package lanewire

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The refusal vocabulary. Every classified failure matches exactly one of
// these, so a caller can branch on the verdict instead of re-parsing a body.
// The distinctions are the ones the keyless runbook §6 earns: a throttled
// lane is alive, a region block is a picker group, a 5xx says nothing about
// the model, and a credential demand is a lane that stopped being keyless.
var (
	// ErrModelUnavailable: the lane answered 400/404/422 for this id. The
	// status IS the identifier verdict.
	ErrModelUnavailable = errors.New("lanewire: model unavailable")
	// ErrRateLimited: a quota wall. Never a dead lane, never a reason to
	// rotate the model out.
	ErrRateLimited = errors.New("lanewire: rate limited")
	// ErrRegionBlocked: the lane serves this client from a country it does
	// not answer. Still offered, in its own picker group.
	ErrRegionBlocked = errors.New("lanewire: region blocked")
	// ErrContentRefused: moderation. A refusal must never ban — the caller
	// rotates and remembers, it never locks out the model.
	ErrContentRefused = errors.New("lanewire: content refused")
	// ErrCredentialRequired: 401/403/407. The lane stopped being keyless;
	// that is an operator-visible fact, never a model verdict.
	ErrCredentialRequired = errors.New("lanewire: credential required")
	// ErrRequestRefused: a 4xx that names neither a model, a region,
	// moderation nor a quota — the request shape itself was refused.
	ErrRequestRefused = errors.New("lanewire: request refused")
	// ErrUpstream: no verdict about the model. Transport failure, no status,
	// any 5xx including 503, or an error frame inside a 200 stream.
	ErrUpstream = errors.New("lanewire: upstream failure")
)

// Error is one classified lane refusal. Kind is one of the sentinels above;
// Unwrap exposes it, so errors.Is works without a type switch.
type Error struct {
	// Kind is the verdict sentinel.
	Kind error
	// Status is the upstream HTTP status (0 for a transport failure or an
	// error frame inside a 200 stream).
	Status int
	// Code is the upstream's machine code when the body carried one
	// (`error.code`, `error.type`, `error_type`, `code`).
	Code string
	// RetryAfter is the lane's own backoff hint, bounded by maxRetryAfter.
	RetryAfter time.Duration
	// Lane and Model name what was being asked for.
	Lane  string
	Model string
	// Body is a bounded, single-line snippet of the upstream body.
	Body string
	// InStream marks an error frame delivered inside a 200 SSE stream.
	InStream bool
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("lanewire: ")
	b.WriteString(e.Kind.Error())
	if e.Lane != "" {
		fmt.Fprintf(&b, " lane=%s", e.Lane)
	}
	if e.Model != "" {
		fmt.Fprintf(&b, " model=%s", e.Model)
	}
	if e.Status != 0 {
		fmt.Fprintf(&b, " status=%d", e.Status)
	} else if e.InStream {
		b.WriteString(" in-stream")
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " code=%s", e.Code)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, " retry_after=%s", e.RetryAfter)
	}
	if e.Body != "" {
		b.WriteString(" body=")
		b.WriteString(e.Body)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Kind }
