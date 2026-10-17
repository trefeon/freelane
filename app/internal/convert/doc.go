// Ported from backend/internal/convert/convert.go (M0 slice 6).
//
// Package convert implements pure OpenAI wire-format normalization for the
// freelane bridge: batched and streaming extraction of the XML tool calls a
// model emits inside content, the content-to-native-tool_calls feed bridge,
// and the SSE frame/error/sanitization helpers the relays emit frames with.
//
// It performs no I/O: every function is a pure transformation over JSON
// decoded from a request body or SSE frame. Not yet carried over from the
// legacy package (each lands with its own slice): the non-streaming response
// accumulator, the typed SSE fast path, the tool-name wire mapper and the
// reasoning-cache binding.
package convert
