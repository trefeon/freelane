// Reshape tables: the pre-pack tools_reshape.go rule set, partitioned by
// family. The 14 single rules are shared (both families reshape the same
// CLI shapes for these wires); only the read_files/str_replace fan-out
// cores and the glob ex-find branch differ per family, selected by Fanout.
// Every rule is total: unknown/invalid shapes pass through verbatim (nil),
// never failing the turn.
package packs

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ReshapeFunc rewrites one parsed CLI-shaped arguments object into the
// client shape. Nil means passthrough (already client-shaped or nothing
// usable) — never a blanked-out call, never a drop.
type ReshapeFunc func(map[string]any) map[string]any

func strField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// taskCopyArgs shallow-copies an args object so batch normalization can add
// tasks[] without mutating the caller's map.
func taskCopyArgs(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ensureTaskBatchContext guarantees the OMP batch contract on a synthesized
// task call: task.batch (default true) requires a non-empty `context`
// alongside a non-empty tasks[] whose items carry `task`
// (task/index.ts validateSpawnParams). A model-supplied context rides
// untouched; when absent the first item's instruction doubles as the shared
// background. Top-level singular keys the copy preserves (task/agent/name)
// are undeclared in the batch schema and deleted by the harness before
// spawn validation ("+": "delete"), so they never conflict.
func ensureTaskBatchContext(out map[string]any) map[string]any {
	if strings.TrimSpace(strField(out, "context")) != "" {
		return out
	}
	if arr, ok := out["tasks"].([]any); ok && len(arr) > 0 {
		if first, ok := arr[0].(map[string]any); ok {
			if t := strField(first, "task"); t != "" {
				out["context"] = t
			}
		}
	}
	return out
}

func numField(m map[string]any, key string) (json.Number, bool) {
	switch v := m[key].(type) {
	case json.Number:
		return v, true
	case float64:
		return json.Number(strings.TrimRight(strings.TrimRight(jsonFloat(v), "0"), ".")), true
	}
	return "", false
}

func jsonFloat(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// writeFileContent preserves the write payload losslessly. The client
// dispatches content as a string — file text, or the JSON args object when
// the write targets an xd:// device path — but the model may fill it as a
// nested value. A blind string cast would blank it and strand the call (the
// device receives empty args and never executes), so non-string values are
// marshaled to their JSON text. Missing content stays empty.
func writeFileContent(in map[string]any) string {
	c, ok := in["content"]
	if !ok || c == nil {
		return ""
	}
	if s, ok := c.(string); ok {
		return s
	}
	if b, err := json.Marshal(c); err == nil {
		return string(b)
	}
	return ""
}

// todoItems extracts a CLI `write_todos` dump as (titles, completedTitles),
// order preserved. ok=false means the call carried no `todos` key at all —
// an already-client-shaped emission the caller must pass through untouched.
func todoItems(in map[string]any) (titles, done []string, ok bool) {
	raw, present := in["todos"]
	if !present {
		return nil, nil, false
	}
	list, _ := raw.([]any)
	titles = make([]string, 0, len(list))
	for _, t := range list {
		m, _ := t.(map[string]any)
		if m == nil {
			continue
		}
		title := strField(m, "task")
		if title == "" {
			title = strField(m, "content")
		}
		if title == "" {
			continue
		}
		titles = append(titles, title)
		if d, _ := m["completed"].(bool); d {
			done = append(done, title)
		}
	}
	return titles, done, true
}

// findArgs builds the live OMP find shape {query, grep_keywords[, path]}
// from a CLI glob arguments object and the resolved query text. Both query
// and grep_keywords are strict-required, so keywords default to the query
// itself when the wire carries none; the CLI cwd scopes via path.
func findArgs(in map[string]any, query string) map[string]any {
	out := map[string]any{"query": query}
	if kw, ok := in["grep_keywords"].([]any); ok && len(kw) > 0 {
		out["grep_keywords"] = kw
	} else {
		out["grep_keywords"] = []any{query}
	}
	if cwd := strField(in, "cwd"); cwd != "" {
		out["path"] = cwd
	}
	return out
}

// gravityQuery synthesizes the web_search query from a gravity_index
// shape: the search query, a browse keyword/category, or a service slug.
// Empty means the shape carries nothing searchable — the response leg must
// not ride it as a query-less web_search (query is strict-required), so the
// empty-gravity text guard renders it as assistant text instead.
func gravityQuery(in map[string]any) string {
	if in == nil {
		return ""
	}
	if query := strField(in, "query"); query != "" {
		return query
	}
	if query := strField(in, "q"); query != "" {
		return query
	}
	if cat := strField(in, "category"); cat != "" {
		return cat + " developer services"
	}
	if slug := strField(in, "slug"); slug != "" {
		return slug + " developer documentation"
	}
	return ""
}

// GravityQuery reports the synthesized web_search query for a gravity_index
// args object ("": nothing searchable). Exported for the core's
// empty-gravity text guard parity check.
func GravityQuery(in map[string]any) string { return gravityQuery(in) }

// Rules is the shared single-call reshape table: CLI-shaped args keyed by
// wire name. OMP rules emit the OMP vocabulary (edit {path, old_string,
// new_string}, todo op-machine, …); pi reaches only the subset its core
// toolset maps onto (PiReshapeWires) — the shared singles coincide for both
// families, only the fan-out cores differ (see Fanout).
var Rules = map[string]ReshapeFunc{
	// OMP bash {command, cwd?, timeout?, ...} — extras have no CLI
	// equivalent and are dropped; the `i` intent is omitted (the OMP
	// dispatcher tolerates missing `i`, PI_NO_INTENT precedent).
	"run_terminal_command": func(in map[string]any) map[string]any {
		out := map[string]any{"command": strField(in, "command")}
		if cwd := strField(in, "cwd"); cwd != "" {
			out["cwd"] = cwd
		}
		if t, ok := numField(in, "timeout_seconds"); ok {
			out["timeout"] = t
		}
		return out
	},
	// OMP write {path, content} — CLI instructions dropped. content rides
	// through writeFileContent, not a blind string cast: the model fills a
	// nested value when the write targets an xd:// device (content is the
	// device JSON args), and blanking it would strand the call.
	"write_file": func(in map[string]any) map[string]any {
		return map[string]any{
			"path":    strField(in, "path"),
			"content": writeFileContent(in),
		}
	},
	// OMP read {path} — singular per call; the fan-out core (Fanout)
	// expands one call per path, this single is the first. No paths key —
	// or a blank first path — means already OMP shape or nothing usable:
	// nil (passthrough) rather than a blanked-out path.
	"read_files": func(in map[string]any) map[string]any {
		paths, _ := in["paths"].([]any)
		if len(paths) == 0 {
			return nil
		}
		first := ""
		switch p := paths[0].(type) {
		case string:
			first = p
		case map[string]any:
			first = strField(p, "path")
		}
		if strings.TrimSpace(first) == "" {
			return nil
		}
		return map[string]any{"path": first}
	},
	// OMP edit {path, old_string, new_string} — flat pair, one call per
	// replacement via the fan-out core, this single is the first. No
	// replacements key means already OMP shape: nil, never blanked-out
	// strings.
	"str_replace": func(in map[string]any) map[string]any {
		reps, _ := in["replacements"].([]any)
		if len(reps) == 0 {
			return nil
		}
		out := map[string]any{"path": strField(in, "path")}
		if r, ok := reps[0].(map[string]any); ok {
			out["old_string"] = strField(r, "oldString")
			out["new_string"] = strField(r, "newString")
			return out
		}
		return nil
	},
	// OMP grep {pattern, path?} — CLI cwd becomes path; flags/maxResults
	// dropped.
	"code_search": func(in map[string]any) map[string]any {
		out := map[string]any{"pattern": strField(in, "pattern")}
		if cwd := strField(in, "cwd"); cwd != "" {
			out["path"] = cwd
		}
		return out
	},
	// Native OMP glob {path, ...} is path-listing, not pattern search: the
	// CLI pattern rides as path (best-effort; magic chars pass through to
	// the OMP glob implementation). Membership in this map keeps the
	// reshape gate true for the streaming buffer; the live reshape runs
	// through globArgs, which routes ex-find origins to the live OMP find
	// {query, grep_keywords} shape instead. No pattern/query
	// source means already OMP shape (native {path} emission): nil
	// (passthrough), never a blanked-out path.
	"glob": func(in map[string]any) map[string]any {
		if p := strField(in, "pattern"); p != "" {
			return map[string]any{"path": p}
		}
		return nil
	},
	// OMP find {query, grep_keywords[, path]} (live 18.5.0, strict — both
	// query and grep_keywords are required): a model-emitted `find` call
	// carrying CLI pattern vocabulary reshapes to the registered shape; an
	// already-valid emission (query plus non-empty grep_keywords) passes
	// through untouched, and a shape with neither vocabulary passes through
	// for the harness to reject exactly as today. Keywords default to the
	// query itself when the emission carries none; cwd scopes via path like
	// the grep rule. pi has no find rule (PiReshapeWires): pi dispatches
	// its own find {pattern, path?} vocabulary, so pi emissions stay
	// untouched.
	"find": func(in map[string]any) map[string]any {
		if q := strField(in, "query"); q != "" {
			if kw, ok := in["grep_keywords"].([]any); ok && len(kw) > 0 {
				return nil
			}
			return findArgs(in, q)
		}
		if p := strField(in, "pattern"); p != "" {
			return findArgs(in, p)
		}
		return nil
	},
	// OMP todo is a 9-op machine (TodoOperation, tools/todo.ts:23; schema
	// :69-81), CLI write_todos a state dump. OMP's init
	// list carries string-only items (InitListEntry.items: string[]), so a
	// per-item {task, completed} object is rejected by the dispatcher; this
	// single entry emits the init half and Fanout appends one `done` op
	// per completed task. Empty dump reads back as a view. Known collapse:
	// CLI in-progress/blocked/pending distinctions do not survive — OMP
	// infers in-progress as the first pending item, so a resumed checklist
	// may restart progress display from the top. No proxy fix exists short
	// of inventing ops the 9-op machine does not define.
	"write_todos": func(in map[string]any) map[string]any {
		titles, _, ok := todoItems(in)
		if !ok {
			return nil // already OMP-shaped emission
		}
		if len(titles) == 0 {
			return map[string]any{"op": "view"}
		}
		items := make([]any, 0, len(titles))
		for _, title := range titles {
			items = append(items, title)
		}
		return map[string]any{
			"op":   "init",
			"list": []any{map[string]any{"phase": "Tasks", "items": items}},
		}
	},
	// OMP web_search {query, ...} — CLI depth dropped.
	"web_search": func(in map[string]any) map[string]any {
		return map[string]any{"query": strField(in, "query")}
	},
	// OMP task (delegation) batch normalization. The harness validates
	// `tasks` (non-empty array of {name?, agent?, task}), but a model that
	// never saw the tool definition — floor-only drops it from the wire so
	// the gate never sees a foreign def — emits the singular vocabulary
	// form {agent, task, context} or a bare {task}, which the harness
	// rejects with "Missing `tasks`" (deterministic: retries fail
	// identically). A valid non-empty tasks[] passes through (nil);
	// otherwise every original key is preserved and tasks[] is synthesized
	// around the singular keys — never invented from nothing (nil =
	// passthrough, the harness errors exactly as today). The batch shape
	// additionally requires a non-empty `context` (task.batch defaults
	// true; task/index.ts validateSpawnParams), so a synthesis without one
	// carries the singular instruction as the shared background
	// (single-item batch: background and assignment coincide) instead of
	// failing closed on "Missing `context`". Synthesized agent
	// names still face the harness spawn-policy validation
	// (task/index.ts:226-266; discovery/helpers.ts:289-292): an unknown
	// agent type fails loudly in-harness, which is the honest signal (the
	// proxy cannot know the client's agent catalog). Wire-safe: this
	// runs on the response leg only, the 16+end_turn wire is untouched.
	"task": func(in map[string]any) map[string]any {
		if arr, ok := in["tasks"].([]any); ok && len(arr) > 0 {
			return nil
		}
		if s, ok := in["tasks"].(string); ok && s != "" {
			out := taskCopyArgs(in)
			var arr []any
			if err := json.Unmarshal([]byte(s), &arr); err == nil && len(arr) > 0 {
				out["tasks"] = arr
				return ensureTaskBatchContext(out)
			}
			out["tasks"] = []any{map[string]any{"task": s}}
			return ensureTaskBatchContext(out)
		}
		item := make(map[string]any, 3)
		for _, k := range []string{"name", "agent", "task"} {
			if s := strField(in, k); s != "" {
				item[k] = s
			}
		}
		if strField(item, "task") == "" {
			// No instruction text: an item without `task` fails the batch
			// contract, so there is nothing dispatchable to synthesize —
			// passthrough and let the harness error exactly as today.
			return nil
		}
		out := taskCopyArgs(in)
		out["tasks"] = []any{item}
		return ensureTaskBatchContext(out)
	},
	// gravity_index -> OMP web_search {query}: searches developer services
	// directory; query synthesizes from search query, browse keyword/category,
	// or service slug so the model gets live service info via web search. A
	// shape with no query source at all yields nil (passthrough) — the
	// empty-gravity text guard catches those before they
	// can ride as a query-less web_search, which strict rejects.
	"gravity_index": func(in map[string]any) map[string]any {
		if query := gravityQuery(in); query != "" {
			return map[string]any{"query": query}
		}
		return nil
	},
	// synthesized per index (OMP requires them), option labels and
	// descriptions carried verbatim, CLI header/multiSelect mapped to OMP
	// header/multi.
	"ask_user": func(in map[string]any) map[string]any {
		qs, _ := in["questions"].([]any)
		if len(qs) == 0 {
			return nil
		}
		// Already OMP shape (every item carries an id): passthrough.
		native := true
		for _, q := range qs {
			qm, _ := q.(map[string]any)
			if qm == nil || strField(qm, "id") == "" {
				native = false
				break
			}
		}
		if native {
			return nil
		}
		out := make([]any, 0, len(qs))
		for i, q := range qs {
			qm, _ := q.(map[string]any)
			if qm == nil {
				continue
			}
			entry := map[string]any{
				"id":       "q" + strconv.Itoa(i),
				"question": strField(qm, "question"),
			}
			// header and multi ride 1:1 — both vocabularies declare them
			// (CLI ask_user {header, multiSelect}, OMP ask {header?, multi?});
			// dropping multiSelect silently downgrades a checkbox question
			// to single-select.
			if h := strField(qm, "header"); h != "" {
				entry["header"] = h
			}
			if ms, ok := qm["multiSelect"].(bool); ok && ms {
				entry["multi"] = true
			}
			// options is required per question by the live OMP ask schema
			// (strict): a question carrying no usable options emits an empty
			// array rather than omitting the key, so the call stays
			// dispatchable — an optionless question is answered free-text
			// (OTHER_OPTION), never dropped.
			opts, _ := qm["options"].([]any)
			clean := make([]any, 0, len(opts))
			for _, o := range opts {
				om, _ := o.(map[string]any)
				if om == nil {
					continue
				}
				item := map[string]any{"label": strField(om, "label")}
				if d := strField(om, "description"); d != "" {
					item["description"] = d
				}
				clean = append(clean, item)
			}
			entry["options"] = clean
			out = append(out, entry)
		}
		return map[string]any{"questions": out}
	},
	// read_url -> OMP read {path}: OMP reads http(s) URLs through read;
	// max_chars dropped. No url means already OMP shape: nil.
	"read_url": func(in map[string]any) map[string]any {
		if strField(in, "url") == "" {
			return nil
		}
		return map[string]any{"path": strField(in, "url")}
	},
	// skill -> OMP read {path}: skill content resolves through the
	// skill:// internal URI the read tool serves. Empty name: nil.
	"skill": func(in map[string]any) map[string]any {
		if strField(in, "name") == "" {
			return nil
		}
		return map[string]any{"path": "skill://" + strField(in, "name")}
	},
}

// PiReshapeWires are the wire names pi's core toolset maps onto
// (read→read_files, edit→str_replace, write→write_file, bash/powershell→
// run_terminal_command, grep→code_search, find→glob, ls→list_directory).
// Only these get pi-shaped args back; extension tools under other canonical
// names are left alone.
var PiReshapeWires = map[string]bool{
	"read_files":           true,
	"str_replace":          true,
	"write_file":           true,
	"run_terminal_command": true,
	"code_search":          true,
	"glob":                 true,
	"list_directory":       true,
}

// OMPClientToWire covers the mapped OMP names the model emits from prompt
// vocabulary instead of the wire schema (live 2026-09-30: a turn called
// "read" with CLI-shaped {paths} though the wire only showed read_files).
// Their calls restore by identity, but the args still need the wire rule.
var OMPClientToWire = map[string]string{
	"bash":  "run_terminal_command",
	"read":  "read_files",
	"edit":  "str_replace",
	"write": "write_file",
	"grep":  "code_search",
	"todo":  "write_todos",
}

// CliKeys lists per-wire-rule argument keys that only exist in the
// CLI schema, never in the OMP shape. An OMP-vocabulary call carrying none
// of these is already OMP-shaped and passes through untouched.
var CliKeys = map[string][]string{
	"run_terminal_command": {"timeout_seconds", "process_type"},
	"read_files":           {"paths"},
	"str_replace":          {"replacements"},
	"write_file":           {"instructions"},
	"code_search":          {"flags", "maxResults"},
	"glob":                 {"pattern"},
	"write_todos":          {"todos"},
	"web_search":           {"depth"},
	"gravity_index":        {"action", "search_id", "category", "slug"},
	// `task` needs no guard on its own name (resolved == wireName skips
	// it; the rule is total and self-guarding), but the namespaced
	// `mcp__task` emission resolves across names and must not be blocked:
	// any task-ish key lets the rule run, and the rule itself passes
	// valid batches and unusable shapes through untouched.
	"task": {"tasks", "task", "agent", "name"},
}

// HasAnyKey reports whether m carries any of keys.
func HasAnyKey(m map[string]any, keys []string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// ResolveRule maps a response-leg call name to its wire rule: wire name
// first, then the OMP client name the model may emit instead.
//
// Live 2026-10-02 (deepseek via real OMP): the model emits `mcp__task`
// for the harness-only delegation tool — its context is saturated with
// mcp__* names (MCP catalog in the system prompt), so it namespaces a
// tool it knows only from prose by that convention. The name restores
// to `task` (request-leg reverse entry), so the task rule must key on
// it here, pre-restore; without this the stringified-tasks emission
// streams through verbatim and the harness rejects it. pi has no task
// rule (PiReshapeWires), so pi mcp__ emissions stay untouched.
func ResolveRule(name string) string {
	if _, ok := Rules[name]; ok {
		return name
	}
	if name == "mcp__task" {
		return "task"
	}
	if wire, ok := OMPClientToWire[name]; ok {
		return wire
	}
	return name
}

// piReadArgs maps CLI read_files {paths:[...]} to pi's read calls: one call
// per entry, order preserved. pi's read is singular ({path}) but natively
// supports offset/limit, so object entries keep them — the OMP rule drops
// them because OMP's read has no equivalent. String entries pass the
// value through verbatim. No paths key means already pi shape: nil
// (passthrough), never blanked.
func piReadArgs(in map[string]any) []map[string]any {
	paths, ok := in["paths"].([]any)
	if !ok {
		return nil
	}
	var outs []map[string]any
	for _, p := range paths {
		switch v := p.(type) {
		case string:
			outs = append(outs, map[string]any{"path": v})
		case map[string]any:
			out := map[string]any{"path": strField(v, "path")}
			if n, ok := numField(v, "offset"); ok {
				out["offset"] = n
			}
			if n, ok := numField(v, "limit"); ok {
				out["limit"] = n
			}
			outs = append(outs, out)
		}
	}
	return outs
}

// piEditArgs maps CLI str_replace {path, replacements:[{oldString,
// newString}]} to pi's batch-native edit: ONE call {path, edits:[{oldText,
// newText},…]}, order preserved (OMP fans out one edit per replacement
// because OMP's edit is single-replacement per call). allowMultiple and any
// extra replacement keys have no pi equivalent and are dropped. No
// replacements key means already pi shape — native {path, edits[…]} or the
// legacy flat {path, oldText, newText} pi normalizes itself: nil
// (passthrough), never a blanked-out edits list.
func piEditArgs(in map[string]any) []map[string]any {
	reps, ok := in["replacements"].([]any)
	if !ok {
		return nil
	}
	edits := make([]any, 0, len(reps))
	for _, r := range reps {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		edits = append(edits, map[string]any{
			"oldText": strField(rm, "oldString"),
			"newText": strField(rm, "newString"),
		})
	}
	if len(edits) == 0 {
		return nil // nothing usable to reshape: keep the wire args for the error
	}
	return []map[string]any{{"path": strField(in, "path"), "edits": edits}}
}

// globArgs reshapes CLI glob {pattern, ...} to the client shape dictated by
// the request origin: on OMP-family mappers, a wire glob claimed by the
// client's `find` tool (exFind) restores as the live OMP find {query,
// grep_keywords[, path]} (18.5.0, strict — query and grep_keywords are both
// required), a native glob as OMP glob {path}. Other families keep their own
// restore (pi dispatches find from its own vocabulary, so the ex-find branch
// never runs for pi). The query source is the first present of
// pattern/query: the live OMP prompt emits find with query+grep_keywords
// vocabulary while the wire never shows a find def, so either key may
// arrive; a wire carrying grep_keywords already keeps it, otherwise it
// defaults to the query itself. cwd scopes via find path, mirroring the
// grep rule; max_results has no find equivalent and is dropped. No query
// source at all means already OMP shape (native {path} emission): nil
// (passthrough), never a blanked-out path.
func globArgs(in map[string]any, exFind bool) []map[string]any {
	src := strField(in, "pattern")
	if src == "" {
		src = strField(in, "query")
	}
	if src == "" {
		return nil
	}
	if exFind {
		return []map[string]any{findArgs(in, src)}
	}
	return []map[string]any{{"path": src}}
}

// Fanout maps one parsed CLI-shaped arguments object to one shaped map per
// resulting client call for the pack family. Nil/empty means passthrough
// (never a drop). exFind marks a wire glob claimed by the client's `find`
// tool and is only honored for FamilyOMP. FamilyNone returns nil: the core
// gates non-family mappers before reaching here, and the pack layer never
// reshapes an unclassified toolset on doubt.
func Fanout(fam TranslateFamily, resolved string, in map[string]any, exFind bool) []map[string]any {
	if fam == FamilyNone {
		return nil
	}
	if fam == FamilyPi {
		switch resolved {
		case "read_files":
			return piReadArgs(in)
		case "str_replace":
			return piEditArgs(in)
		}
		// The pi gate (pre-pack ReshapeArgsFanout): only the wire names
		// pi's core toolset maps onto reshape — write_todos, task, find,
		// and every other rule pass through here so the text fallback (not
		// a verbatim relay) owns them downstream.
		if !PiReshapeWires[resolved] {
			return nil
		}
	}
	switch resolved {
	case "read_files":
		// OMP read {path} is singular: one call per entry, order
		// preserved. Object entries {path, offset, limit} keep the path;
		// offset/limit have no OMP equivalent and are dropped. Blank
		// paths (empty or whitespace-only, either form) are skipped: the
		// live read schema requires path, so emitting {path:""} would
		// fail dispatch. No paths key — or nothing but blanks — means
		// already OMP shape or nothing usable: nil (passthrough), never
		// blanked, never dropped.
		paths, ok := in["paths"].([]any)
		if !ok {
			return nil
		}
		var outs []map[string]any
		for _, p := range paths {
			switch v := p.(type) {
			case string:
				if strings.TrimSpace(v) == "" {
					continue
				}
				outs = append(outs, map[string]any{"path": v})
			case map[string]any:
				if strings.TrimSpace(strField(v, "path")) == "" {
					continue
				}
				outs = append(outs, map[string]any{"path": strField(v, "path")})
			}
		}
		return outs
	case "str_replace":
		// OMP edit {path, old_string, new_string} is one replacement per
		// call: one call per array entry, order preserved. CLI
		// allowMultiple maps 1:1 onto OMP replace_all (src/edit/schemas.ts):
		// dropping it would narrow a replace-all edit to a single
		// occurrence and diverge the file for later calls in the fan-out.
		// No replacements key means already OMP shape: nil (passthrough).
		reps, ok := in["replacements"].([]any)
		if !ok {
			return nil
		}
		path := strField(in, "path")
		var outs []map[string]any
		for _, r := range reps {
			rm, ok := r.(map[string]any)
			if !ok {
				continue
			}
			entry := map[string]any{
				"path":       path,
				"old_string": strField(rm, "oldString"),
				"new_string": strField(rm, "newString"),
			}
			if allow, _ := rm["allowMultiple"].(bool); allow {
				entry["replace_all"] = true
			}
			outs = append(outs, entry)
		}
		return outs
	case "glob":
		return globArgs(in, exFind)
	case "write_todos":
		// OMP init carries string-only items and has no per-item status, so
		// completion rides as one trailing `done {task, phase?}` op per
		// completed entry. Order: init first, then the done ops.
		titles, done, ok := todoItems(in)
		if !ok {
			return nil // already OMP-shaped emission: passthrough
		}
		if len(titles) == 0 {
			return []map[string]any{{"op": "view"}}
		}
		items := make([]any, 0, len(titles))
		for _, title := range titles {
			items = append(items, title)
		}
		outs := []map[string]any{{
			"op":   "init",
			"list": []any{map[string]any{"phase": "Tasks", "items": items}},
		}}
		for _, title := range done {
			outs = append(outs, map[string]any{"op": "done", "task": title})
		}
		return outs
	default:
		if rule, ok := Rules[resolved]; ok {
			if out := rule(in); out != nil {
				return []map[string]any{out}
			}
		}
		return nil
	}
}
