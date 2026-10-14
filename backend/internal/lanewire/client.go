package lanewire

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"freebuff-proxy/backend/internal/lanes"
)

// DefaultUserAgent identifies the gateway to a keyless upstream. Lanes do not
// gate on a client identity the way the account-bound upstream does; this is
// a courtesy header, not an auth claim.
const DefaultUserAgent = "freelane-proxy"

// Options configure one lane client.
type Options struct {
	// HTTPClient is the transport. nil uses a plain http.Client with no
	// timeout: the caller's context owns the deadline, so a streaming turn is
	// never cut off by a client-side total timeout.
	HTTPClient *http.Client
	// UserAgent overrides DefaultUserAgent.
	UserAgent string
	// Headers are extra static headers sent on every request. An
	// Authorization entry is rejected at construction — the keyless invariant
	// is enforced in code, not left to review.
	Headers map[string]string
}

// Client speaks one lane's wire. It holds no credential and has no field one
// could be stored in: the keyless guarantee is structural, not a policy.
type Client struct {
	lane      lanes.Lane
	http      *http.Client
	userAgent string
	headers   map[string]string
}

// New builds a client for lane. The lane is expected to come from a
// registered lanes.Registry; New re-checks the one thing that decides whether
// the client can work at all — that the lane declares a chat path.
func New(lane lanes.Lane, opts Options) (*Client, error) {
	if _, ok := lane.ShapePath(lanes.ShapeChat); !ok {
		return nil, fmt.Errorf("lanewire: lane %q declares no chat path", lane.ID)
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Transport: http.DefaultTransport}
	} else {
		clone := *httpClient
		httpClient = &clone
	}
	// A redirect is legal on the lane wire, but an https request must never
	// be walked down to plaintext: a keyless lane still carries the client's
	// prompts on that link.
	prev := httpClient.CheckRedirect
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("lanewire: refusing https→http redirect to %s", req.URL.Redacted())
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return fmt.Errorf("lanewire: stopped after 10 redirects")
		}
		return nil
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	headers := make(map[string]string, len(opts.Headers))
	for k, v := range opts.Headers {
		headers[http.CanonicalHeaderKey(k)] = v
	}
	if _, bad := headers["Authorization"]; bad {
		return nil, fmt.Errorf("lanewire: lane %q may not set Authorization; a keyless lane is unauthenticated by definition", lane.ID)
	}
	return &Client{lane: lane, http: httpClient, userAgent: ua, headers: headers}, nil
}

// Lane reports which lane this client speaks.
func (c *Client) Lane() lanes.Lane { return c.lane }

// URL is the absolute URL of one of the lane's declared paths. An undeclared
// shape is a configuration error, not a request to guess at.
func (c *Client) URL(path string) string { return c.lane.BaseURL + path }

// do performs one lane request and returns a 2xx response whose body is still
// unread, or a classified refusal. Every non-2xx body is drained and closed
// here so a refusal cannot leak a connection.
func (c *Client) do(ctx context.Context, shape lanes.Shape, model string, body []byte, stream bool, extra map[string]string) (*http.Response, error) {
	path, ok := c.lane.ShapePath(shape)
	if !ok {
		return nil, fmt.Errorf("lanewire: lane %q does not serve the %s shape", c.lane.ID, shape)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL(path), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("lanewire: building %s request for lane %q: %w", shape, c.lane.ID, err)
	}
	c.applyHeaders(req, stream, extra)
	resp, err := c.http.Do(req)
	if err != nil {
		// Transport failure: no status means no verdict about the model.
		return nil, &Error{Kind: ErrUpstream, Lane: c.lane.ID, Model: model, Body: snippet([]byte(err.Error()))}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() { _ = resp.Body.Close() }()
		refusal, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodySnippet*4))
		return nil, Classify(resp.StatusCode, resp.Header, refusal, c.lane.ID, model)
	}
	return resp, nil
}

// applyHeaders assembles the request headers. There is deliberately no
// Authorization branch: a lane that needs a credential is not a lane.
func (c *Client) applyHeaders(req *http.Request, stream bool, extra map[string]string) {
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("User-Agent", c.userAgent)
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		canonical := http.CanonicalHeaderKey(k)
		if canonical == "Authorization" {
			// Unreachable through New (static headers are rejected at
			// construction) and dropped here for the per-request map too.
			continue
		}
		req.Header.Set(canonical, v)
	}
}
