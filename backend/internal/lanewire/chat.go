package lanewire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"freebuff-proxy/backend/internal/lanes"
)

// Request is one lane turn. Body is the gateway's already-normalized OpenAI
// chat body and is forwarded as-is apart from the model field: a lane is a
// different TRANSPORT, not a different vocabulary, so the existing convert IR
// is reused rather than re-derived per lane. A lane that would need its own
// request translation is a lane that is translating, not forwarding.
type Request struct {
	// Model is the lane's own upstream id — never the namespaced or aliased
	// form the client sent.
	Model string
	// Body is the normalized chat body; its `model` field is replaced with
	// Model before the request leaves.
	Body []byte
	// Stream asks for an SSE stream.
	Stream bool
	// Headers are per-request extras; Authorization is dropped (see
	// Client.applyHeaders).
	Headers map[string]string
}

// ChatCompletions performs one lane chat turn and returns the unread response
// body: the SSE stream for a streaming turn, the JSON document otherwise. The
// caller owns the returned reader and must close it.
//
// A model the lane does not declare is refused before any request leaves the
// process: the lane's own table is the contract, and forwarding an id the
// lane never advertised only buys a 404.
func (c *Client) ChatCompletions(ctx context.Context, req Request) (io.ReadCloser, error) {
	if !c.declares(req.Model) {
		return nil, &Error{
			Kind:  ErrModelUnavailable,
			Lane:  c.lane.ID,
			Model: req.Model,
			Body:  "model is not declared by lane " + c.lane.ID,
		}
	}
	body, err := withModel(req.Body, req.Model)
	if err != nil {
		return nil, fmt.Errorf("lanewire: lane %q request body: %w", c.lane.ID, err)
	}
	resp, err := c.do(ctx, lanes.ShapeChat, req.Model, body, req.Stream, req.Headers)
	if err != nil {
		return nil, err
	}
	if !req.Stream {
		return c.readJSON(resp, req.Model)
	}
	return newStreamBody(resp, c.lane.ID, req.Model), nil
}

// withModel rewrites the body's `model` field to the lane's own upstream id.
//
// The client sent a namespaced or aliased id; the lane only knows its own.
// Forwarding the client's string verbatim is the failure this prevents: the
// alias resolves correctly in the registry and then 404s on the wire, with
// the whole suite green.
func withModel(body []byte, model string) ([]byte, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	payload["model"] = model
	return json.Marshal(payload)
}

// readJSON consumes a non-streaming lane answer whole, because an error
// envelope can arrive inside a 200 body and a turn that produced no content
// must not be relayed downstream as a success.
func (c *Client) readJSON(resp *http.Response, model string) (io.ReadCloser, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &Error{Kind: ErrUpstream, Lane: c.lane.ID, Model: model, Body: snippet([]byte(err.Error()))}
	}
	if refusal := streamFrameError(body, c.lane.ID, model); refusal != nil {
		return nil, refusal
	}
	return io.NopCloser(bytes.NewReader(body)), nil
}

// declares reports whether the lane's own table names model.
func (c *Client) declares(model string) bool {
	for _, m := range c.lane.Models {
		if m.ID == model {
			return true
		}
	}
	return false
}

// ModelIDs returns the lane's upstream ids.
func (c *Client) ModelIDs() []string {
	out := make([]string, 0, len(c.lane.Models))
	for _, m := range c.lane.Models {
		out = append(out, m.ID)
	}
	return out
}
