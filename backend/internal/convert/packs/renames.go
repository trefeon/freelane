// Rename maps: the pre-pack clientToOfficial table (106 unique lowercase
// keys, zero conflicting targets), partitioned across packs by harness
// affinity. RenameUnion (packs.go) reunites them first-claim-wins, so the
// wire sees exactly the old table: same keys, same targets.
//
// Shared core rows: the CLI-vocabulary names every agentic harness reuses
// (read/edit/write/bash/grep/ls/find) live in the pi pack — pi is the
// reference core-toolset harness — and generic harnesses resolve through
// the union. find→glob is additionally declared by omp (its live 18.5.0
// rider: OMP find rides the wire as CLI glob); both declarations carry the
// identical target, so claim priority never changes the wire.
package packs

// ompRenames is the OMP pack's rename subset: the single live rider.
var ompRenames = map[string]string{
	// OMP find (live 18.5.0: semantic search {query, grep_keywords},
	// strict) rides as CLI glob {pattern}, an official floor name with
	// zero new gate surface. The response leg restores wire glob calls of
	// ex-find origin to `find` with the registered {query,
	// grep_keywords} shape (globArgs ex-find branch) — and reshapes
	// model-emitted `find` names to it (the find rule) — so the client
	// dispatches what it declared. A verbatim find def must never ride:
	// any foreign-schema definition alongside the floor trips the gate.
	"find": "glob",
}

// piWindowsRenames is the pi-windows variant's rename subset: the one row
// that differs from a default pi session. All other core rows resolve
// through the shared pi table in the union.
var piWindowsRenames = map[string]string{
	// Pi tools + one OMP rider (verified against the harness corpora:
	// powershell is pi's Windows shell registration).
	"powershell": "run_terminal_command",
}

// piRenames is pi's core toolset: every name pi's own vocabulary maps
// onto a canonical wire name (read→read_files, edit→str_replace,
// write→write_file, bash→run_terminal_command, grep→code_search,
// find→glob, ls→list_directory). Only these get pi-shaped args back;
// extension tools under other canonical names are left alone.
var piRenames = map[string]string{
	"read":  "read_files",
	"edit":  "str_replace",
	"write": "write_file",
	"bash":  "run_terminal_command",
	"grep":  "code_search",
	"find":  "glob",
	"ls":    "list_directory",
}

// codexRenames covers the codex/OpenAI-harness shell vocabulary.
var codexRenames = map[string]string{
	"shell":          "run_terminal_command",
	"shell_command":  "run_terminal_command",
	"local_shell":    "run_terminal_command",
	"container_exec": "run_terminal_command",
	"exec_command":   "run_terminal_command",
	"exec":           "run_terminal_command",
}

// genericRenames covers every other corpus harness: harness-specific names
// whose behavior genuinely matches the official target. Names shared with
// the pi core table (read/edit/write/bash/grep/ls) are NOT repeated here;
// they resolve through the union.
var genericRenames = map[string]string{
	// Claude Code / generic agentic CLIs (minus the pi-core names above)
	"view":      "read_files",
	"execute":   "run_terminal_command",
	"todo":      "write_todos",
	"todowrite": "write_todos",

	// Cline / Roo Code
	"read_file":           "read_files",
	"write_to_file":       "write_file",
	"replace_in_file":     "str_replace",
	"execute_command":     "run_terminal_command",
	"list_files":          "list_directory",
	"search_files":        "code_search",
	"apply_diff":          "apply_patch",
	"edit_file":           "str_replace",
	"search_replace":      "str_replace",
	"search_and_replace":  "str_replace",
	"codebase_search":     "code_search",
	"update_todo_list":    "write_todos",
	"read_command_output": "run_terminal_command",
	"editor":              "str_replace",
	"fetch_web":           "read_url",
	"search":              "code_search",

	// Aider
	"command":       "run_terminal_command",
	"replace_lines": "str_replace",

	// Qwen-Code
	"run_shell_command": "run_terminal_command",
	"grep_search":       "code_search",
	"todo_write":        "write_todos",
	"web_fetch":         "read_url",
	"save_memory":       "write_todos",

	// Goose
	"developer__shell":       "run_terminal_command",
	"developer__bash":        "run_terminal_command",
	"developer__text_editor": "str_replace",
	"developer__read":        "read_files",
	"developer__write":       "write_file",
	"developer__edit":        "str_replace",
	"computer__execute":      "run_terminal_command",
	// Goose dot-mangled forms (model rewrites __ to . on the wire)
	"developer.shell":       "run_terminal_command",
	"developer.text_editor": "str_replace",

	// Continue (keys are matched lowercase)
	"readfile":             "read_files",
	"editfile":             "str_replace",
	"createnewfile":        "write_file",
	"runterminalcommand":   "run_terminal_command",
	"grepsearch":           "code_search",
	"globsearch":           "glob",
	"fetchurlcontent":      "read_url",
	"searchweb":            "web_search",
	"viewsubdirectory":     "list_directory",
	"singlefindandreplace": "str_replace",
	// Continue — the shipped BuiltInToolNames are snake_case
	// (reference/agents/continue core/tools/builtIn.ts, corpus-proven);
	// the concatenated keys above predate that and no longer match, so
	// these three scalar-shaped tools were virtualizing instead of
	// translating. Their canonical defs (web_search{query},
	// read_url{url}, glob{pattern}) match the client shapes 1:1.
	"search_web":        "web_search",
	"fetch_url_content": "read_url",
	"file_glob_search":  "glob",
	// Kimi-CLI (reference/agents/kimi-cli src/kimi_cli/tools/*)
	"writefile":   "write_file",
	"settodolist": "write_todos",
	"fetchurl":    "read_url",
	// Crush (reference/agents/crush internal/agent/tools/*.go)
	"todos": "write_todos",
	"rg":    "code_search",

	// edit-diff belongs to another harness (not pi core); kept here.
	"edit-diff": "apply_patch",
	// Kilocode / OpenCode
	"execute_bash": "run_terminal_command",
	"fuzzy_search": "code_search",
	"list_dir":     "list_directory",
	"websearch":    "web_search",
	"webfetch":     "read_url",

	// Gemini-CLI (reference/agents/gemini-cli packages/core/src/tools/
	// definitions/base-declarations.ts wire names + tool-names.ts legacy aliases)
	"read_many_files":     "read_files",
	"replace":             "str_replace",
	"google_web_search":   "web_search",
	"activate_skill":      "skill",
	"search_file_content": "code_search",
	// Hermes (reference/agents/hermes-agent toolsets.py + agent/* tool refs)
	"terminal":     "run_terminal_command",
	"execute_code": "run_terminal_command",
	"web_extract":  "read_url",
	"patch":        "str_replace",
	"todo_list":    "write_todos",
	"skills_list":  "skill",
	"skill_view":   "skill",
	"skill_manage": "skill",
	// OpenHands agent-server (reference/harnesses/OpenHands __tests__ tool_call
	// fixtures carry the wire function name; terminal shares the Hermes entry)
	"invoke_skill": "skill",
	"run_ipython":  "run_terminal_command",
	// Crush-additions (reference/agents/crush internal/agent/tools/*.go)
	"fetch":       "read_url",
	"multiedit":   "str_replace",
	"sourcegraph": "code_search",
	// Kimi-additions (reference/agents/kimi-cli src/kimi_cli/tools/file/replace.py)
	"strreplacefile": "str_replace",
	// Codewhale (reference/agents/Codewhale crates/tui/src/tools/*.rs)
	"exec_shell":  "run_terminal_command",
	"fetch_url":   "read_url",
	"web.fetch":   "read_url",
	"grep_files":  "code_search",
	"file_search": "glob",
	// jcode (reference/agents/jcode crates/jcode-tool-types/src/lib.rs aliases +
	// crates/jcode-app-core/src/tool/*.rs; multiedit/patch share entries above)
	"shell_exec": "run_terminal_command",
	"agentgrep":  "code_search",
	"file_grep":  "code_search",
	"todoread":   "write_todos",
	"todo_read":  "write_todos",
	// Reasonix (reference/agents/DeepSeek-Reasonix internal/tool/builtin/*.go)
	"multi_edit":    "str_replace",
	"complete_step": "write_todos",

	// Cursor
	"strreplace": "str_replace",
}
