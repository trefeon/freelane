// Ported from backend/internal/convert/convert.go (M0 slice 6).
//
// Package convert implements pure OpenAI wire-format normalization for the
// freelane bridge: request sanitization (parameter whitelist,
// developer-to-system role rewrite, tool-schema normalization, prompt
// compression, cache_control injection, reasoning-effort clamping), batched
// and streaming extraction of the XML tool calls a model emits inside
// content, the content-to-native-tool_calls feed bridge, the non-streaming
// response accumulator, and the SSE frame/error/sanitization helpers the
// relays emit frames with.
//
// It performs no I/O: every function is a pure transformation over JSON
// decoded from a request body or SSE frame. The request pipeline and its
// knobs landed with slice 8. Still pending from the legacy package (each
// lands with its own slice): the typed SSE fast path, the tool-name wire
// mapper (plus its IR), the reasoning-cache binding, and the
// reasoning-lookup env binding.
package convert
