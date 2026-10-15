// Frozen vendor-snapshot constants for the XML tool-call output format.
//
// The tag/key names below came from the vendor's tool constants
// (common/src/tools/constants.ts) and are kept as plain source constants:
// the model output this bridge parses uses exactly these names
// (cb_tool_name / cb_easp / codebuff_tool_call), so they must not drift.
package convert

// ToolNameParam is the JSON key carrying the tool name inside a
// codebuff_tool_call payload.
const ToolNameParam = "cb_tool_name"

// EndsAgentStepParam is the stop sentinel inside a codebuff_tool_call
// payload, never a tool argument.
const EndsAgentStepParam = "cb_easp"

// ToolXMLName is the canonical XML tag for vendor tool calls in model output.
const ToolXMLName = "codebuff_tool_call"
