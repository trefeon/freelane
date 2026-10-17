// Ported from backend/internal/convert/toolnames.go (M0 slice 6).
//
// Frozen wire-format constants for the XML tool-call output format.
//
// The model output this bridge parses uses exactly these names
// (cb_tool_name / cb_easp / codebuff_tool_call), so they are plain source
// constants and must not drift. The legacy tree generated the table in
// toolnames_gen.go from the vendor's common/src/tools/constants.ts; the
// generator is not carried over, so this file is now the source of truth.

package convert

// ToolNameParam is the JSON key carrying the tool name inside a
// codebuff_tool_call payload.
const ToolNameParam = "cb_tool_name"

// EndsAgentStepParam is the stop sentinel inside a codebuff_tool_call
// payload, never a tool argument.
const EndsAgentStepParam = "cb_easp"

// ToolXMLName is the canonical XML tag for vendor tool calls in model output.
const ToolXMLName = "codebuff_tool_call"
