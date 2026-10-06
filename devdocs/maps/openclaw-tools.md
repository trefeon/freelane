# OpenClaw built-in tool mapping (68 rows)

Source: reference/harnesses/openclaw. Roots: src/agents/agent-tools.ts:96 → src/agents/core-coding-tools.ts:85 + src/agents/openclaw-tools.ts:94 + tool-search controls (src/agents/tool-search.ts; names src/agents/tool-search-types.ts:11-14). Worker variants: src/worker/worker-session-tools.ts:60. Serve: src/mcp/openclaw-tools-serve.ts:60-105, src/mcp/plugin-tools-serve.ts + plugin-tools-handlers.ts:59. Trajectory toTrajectoryToolDefinitions (src/trajectory/runtime.ts:416) is a sanitizer, not a tool. Risk taxonomy: src/security/dangerous-tools.ts.
Cross-cutting: strict=NONE everywhere (no field on AnyAgentTool, src/agents/tools/common.ts:58-64); closed schemas validated via Value.Check (e.g. worker-session-tools.ts:69,116).

| tool | kind | params | required-strict | source | notes |
|---|---|---|---|---|---|
| ls | fs-read | LsToolSchema {path?, cursor?} paginated | required: none; strict: none | src/agents/sessions/tools/ls.ts:89 | workspace-guardable (core-coding-tools.ts:164-177); read-only family |
| read | fs-read | {path, offset?, limit?}; images attach to context | required: path; strict: none | src/agents/sessions/tools/read.ts:382 | skill/attachment read exceptions; memory-flush allowlisted (agent-tools.ts:91) |
| edit | fs-write | {path, oldText/newText…} exact replacement | required: path+replacement; strict: none | src/agents/sessions/tools/edit.ts:396 | host+sandboxed variants; memoryWriteProvenance |
| write | fs-write | {path, content}; creates parents | required: path+content; strict: none | src/agents/sessions/tools/write.ts:523 | memory-flush append-only wrap (agent-tools.ts:684-698) |
| bash | shell | {command, cwd?, timeout?}; output to temp on trunc | required: command; strict: none | src/agents/sessions/tools/bash.ts:196 | session coding set read/bash/edit/write |
| find | fs-read | {glob, dir?} gitignore-aware, capped | required: none noted; strict: none | src/agents/sessions/tools/find.ts:170 | read-only family |
| grep | fs-read | {pattern, dir?} path:line, capped | required: none noted; strict: none | src/agents/sessions/tools/grep.ts:138 | read-only family |
| apply_patch | fs-write | applyPatchSchema: *** Begin/End Patch text | required: patch body; strict: none | src/agents/apply-patch.ts:138 | DANGEROUS (:24 dangerous-tools); config enabled + model allowlist (agent-tools.ts:302-309) |
| exec | shell | lazy exec {command, workdir?, timeout?, background?…} | required: command; strict: none | src/agents/lazy-exec-tool.ts:51 | DANGEROUS; ask-policy + scheduler host-pin (agent-tools.ts:513-519); Code Mode reuses name exec (code-mode-control-tools.ts:11) |
| process | shell | {action?…} background-exec follow-up | required: none noted; strict: none | src/agents/lazy-process-tool.ts:28 | availability ref post-auth (agent-tools.ts:747) |
| wait | control | Code Mode wait | required: run-scoped; strict: none | src/agents/code-mode-control-tools.ts:13 | code-mode only; allowlisted w/ exec |
| dashboard | ui-state | DashboardToolSchema action enum (read, tab_*, widget_*, focus_tab, set_presentation…) | required: action; strict: none | src/agents/tools/dashboard-tool.ts:284 (schema :48) | focus_tab/set_presentation need connected Control UI |
| nodes | device | NodesToolSchema action + ~20 Optional per-action fields (node, deviceId, invokeCommand/ParamsJson, notify, camera, location…) | required: action-driven; strict: none | src/agents/tools/nodes-tool.ts:188 (props :95-167) | DANGEROUS+owner-only; workspace guard |
| mobile_ui | device | a11y snapshot observe-or-act | required: action-driven; strict: none | src/agents/tools/mobile-ui-tool.ts:535 | DANGEROUS+owner-only; sequential; confirmed=true for state change; UI text untrusted |
| computer | device | v2 action schema, paired/session scope | required: action-driven; strict: none | src/agents/tools/computer-tool.ts:167 | DANGEROUS+owner-only; direct-only catalog; vision-gated |
| automations (alias cron) | scheduler | createCronToolSchema: action + job/schedule/trigger/payload/sessionTarget… flat, per-action runtime validation | required: action; strict: none | src/agents/tools/cron-tool.ts:232; name automations-tool-name.ts:6 | control-plane+DANGEROUS; creator allowlist capture; gateway_exec ask:always; MCP id cron (openclaw-tools-serve-config.ts:25) |
| sessions | session-mgmt | SessionsToolSchema action (cloud_profiles, patch≤100 targets, group_*, pin/archive, model override, assign_owner, reset/delete) | required: action; strict: none | src/agents/tools/sessions-tool.ts:349 | owner-only |
| screen | ui | ScreenToolSchema panel/pane/focus/navigate + sessionKey? | required: action-driven; strict: none | src/agents/tools/screen-tool.ts:103 | owner-only; requesting browser only |
| terminal | shell/ui | TerminalToolSchema list/read/resize/close/input | required: action-driven; strict: none | src/agents/tools/terminal-tool.ts:108 | DANGEROUS+owner-only; input needs approval unless policy allows |
| portal | network | PortalToolSchema+Output action open/list/close + port/path | required: action (+port); strict: none | src/agents/tools/portal-tool.ts:59 | DANGEROUS+owner-only; worker twin validates WorkerPortalParamsSchema (worker-session-tools.ts:111) |
| message | channel | flat action schema + presentation builders | required: action/target-driven; strict: none | src/agents/tools/message-tool-execution.ts:254 | reply-ownership; sourceReplyOnly modes |
| show_widget | ui | createShowWidgetToolSchema {markup, kind?, name?…} | required: markup; strict: none | src/canvas/widget-tool.ts:325 | inline vs pinned-only (openclaw-tools.ts:321-327) |
| heartbeat_respond | control | heartbeat outcome | required: outcome; strict: none | src/auto-reply/heartbeat-tool-response.ts:10 | heartbeat runs only (agent-tools.ts:170-174) |
| tts | media | TtsToolSchema {text, channel?, timeoutMs?} | required: text; strict: none | src/agents/tools/tts-tool.ts:54 | explicit voice intent only; no duplicate text |
| github_identity_status | vcs-read | {} closed | required: none; strict: none (closed) | src/agents/tools/github-identity-status-tool.ts:14 | read-only, secret-free |
| github_publish | vcs-write | {…} closed | required: none noted; strict: none (closed) | src/agents/tools/github-publish-tool.ts:21 | draft PR; waits on busy workspace; creds on gateway |
| transcripts | media | action start/stop/import/summarize/inspect/list/read | required: action; strict: none | src/agents/tools/transcripts-tool.ts:365 | meeting lifecycle + notes |
| image_generate | media-gen | action? (generate/status/list) + prompt/refs/count/aspectRatio/resolution/format/background | required: none (action Optional); strict: none | src/agents/tools/image-generate-tool.ts:342 | background call-once→await→visible reply + attachment |
| music_generate | media-gen | action? triad + prompt/lyrics/refs | required: none; strict: none | src/agents/tools/music-generate-tool.ts:216 | same background contract |
| video_generate | media-gen | action? triad; refs as first_frame/last_frame/reference_image | required: none; strict: none | src/agents/tools/video-generate-tool.ts:365 | same background contract |
| view_image | media-read | {image/images?…} | required: image input; strict: none | src/agents/tools/image-tool.ts:721 | direct-only w/ vision; legacy $name rejected |
| pdf | doc | PdfToolSchema action + provider/model/auth | required: action-driven; strict: none | src/agents/tools/pdf-tool.ts:640 | needs agentDir; deferred model resolution |
| gateway | admin | GatewayToolSchema action∈GATEWAY_ACTIONS + note?; update variant {action:update.run} | required: action; strict: none | src/agents/tools/gateway-tool.ts:136 (schemas :110-126) | control-plane+DANGEROUS; reads gated; update.run owner-only explicit, auto restart+notice |
| plugins | admin | PluginsToolSchema action (list/install/enable/disable/uninstall/reload) closed | required: action; strict: none (closed :98) | src/agents/tools/plugins-tool.ts:104 | control-plane+DANGEROUS; no-restart reload |
| openclaw (delegate) | agent | OpenClawDelegateSchema {message, sessionId?} | required: message; strict: none (closed) | src/agents/tools/openclaw-delegate-tool.ts:79 | owner-only; direct-only; one-call human approval |
| openclaw (system-agent) | agent-admin | setup authority cli/gateway surface | required: run-scoped; strict: none | src/agents/tools/system-agent-tool.ts:433 | MCP id openclaw; never catalog-discoverable |
| agents_list | agent-read | AgentsListToolSchema closed | required: none noted; strict: none (closed) | src/agents/tools/agents-list-tool.ts:67 | roster/status |
| get_goal | state-read | goal read | required: none; strict: none | src/agents/tools/goal-tools.ts:75 | objective/status/usage/budget |
| create_goal | state-write | {objective, token_budget?} | required: objective; strict: none | src/agents/tools/goal-tools.ts:93 | explicit-request only; fails if exists |
| update_goal | state-write | {complete/blocked…} | required: action-driven; strict: none | src/agents/tools/goal-tools.ts:119 | complete-if-verified; blocked after ≥3 turns; no reply |
| skill_workshop | skill-auth | review/revision/proposal/history/list actions | required: action-driven; strict: none | src/agents/tools/skill-workshop-tool.ts:168; library variant skill-workshop-tool-library.ts:14 | personal writes publish on request only; worker transport descriptor (worker-session-tools.ts:64-75) |
| progress_card | state-write | whole-card replace | required: card; strict: none | src/agents/tools/progress-card-tool.ts:33 | multi-step work only; inclusion-gated |
| structured_output | control | run-provided collector schema | required: schema-driven; strict: none | src/agents/tools/structured-output-tool.ts:58 | swarm-collector only; direct-only; deny mode |
| ask_user | human-loop | {questions[1-3]{id,header,question,options[2-4],multiSelect?}, timeoutSeconds?} closed | required: questions; strict: none (closed) | src/agents/tools/ask-user-tool.ts:493 | blocking, main-session-only |
| secrets | human-loop | blocking question → SecretRef | required: question; strict: none | src/agents/tools/secrets-tool.ts:253 | egress-only, exact allowedHosts, no plaintext |
| sessions_list | session-read | all-Optional (kinds,limit,offset,active*,relationship,pinned,search,archived,include*…) | required: none; strict: none | src/agents/tools/sessions-list-tool.ts:145 | visibility policy |
| sessions_history | session-read | {sessionId?, includeTools?…} | required: none noted; strict: none | src/agents/tools/sessions-history-tool.ts:407 | read-scope key honored |
| sessions_search | session-read | {query, sessionKey?, limit?} | required: query; strict: none | src/agents/tools/sessions-search-tool.ts:336 | bounded length/limit |
| conversations_list | channel | opaque external addresses | required: none noted; strict: none | src/agents/tools/conversation-tools.ts:115 | DANGEROUS+owner-only |
| conversations_send | channel | {conversationRef, message…} direct | required: target+message; strict: none | src/agents/tools/conversation-tools.ts:149 | no local run |
| conversations_turn | channel | {conversationRef, message…, wait…} | required: target+message; strict: none | src/agents/tools/conversation-tools.ts:192 | inline correlated reply |
| sessions_send | session-msg | {sessionKey?,label?,agentId?,message,timeoutSeconds?,watch?,mode?:notify/steer} | required: message; strict: none | src/agents/tools/sessions-send-tool.ts:328 | DANGEROUS; worker twin needs sessionKey+message (worker-session-tools.ts:97); no_reply terminal |
| sessions_spawn | session-spawn | {task/message,label?,model?,workspace?,inheritedPolicy…} | required: task/message; strict: none | src/agents/tools/sessions-spawn-tool.ts:370 | DANGEROUS; worker twin {task!,runTimeoutSeconds?≤86400} (worker-session-tools.ts:80); attenuated inheritance |
| agents_wait | agent | {ids[1..MAX], timeoutSeconds?} | required: ids; strict: none | src/agents/tools/agents-wait-tool.ts:300 | wait keeps turn active; timeout≠cancel |
| sessions_yield | control | requester-yield claim | required: run-scoped; strict: none | src/agents/tools/sessions-yield-tool.ts:44 | direct-only; requester-key filtered |
| subagents | agent | list/wait(taskIds)/cancel(taskId) | required: action-driven; strict: none | src/agents/tools/subagents-tool.ts:362 | wait keeps turn active |
| session_status | session-read | SessionStatusToolSchema | required: none noted; strict: none | src/agents/tools/session-status-tool.ts:588 | status/model/delivery snapshot |
| web_search | network | JSON schema required:[query] {query,count?,country?,language?,freshness?,date_after/before?,domain_filter?…} | required: query; strict: none | src/agents/tools/web-search.ts:99 (schema :21-77) | null when disabled; late-bind creds; cached |
| web_fetch | network | WebFetchSchema {url, extractMode?…} | required: url; strict: none | src/agents/tools/web-fetch.ts:959 | SSRF-guarded; hostname allowlist |
| suggest_task | task | follow-up flag payload | required: payload; strict: none | src/agents/tools/task-suggestion-tools.ts:78 | gateway-mode only (openclaw-tools.ts:423) |
| dismiss_task | task | withdraw ref | required: ref; strict: none | src/agents/tools/task-suggestion-tools.ts:123 | same gating |
| tool_search | meta-search | {query?/queries?…} lexical ENGLISH-ONLY | required: query-ish; strict: none | src/agents/tool-search.ts:304 | ≤50 results; needs includeToolSearchControls |
| tool_describe | meta-search | {id} → full schema+metadata | required: id; strict: none | src/agents/tool-search.ts:366 | on-demand schema load |
| tool_call | meta-search | {id/name, args?} exact call | required: id/name; strict: none | src/agents/tool-search.ts:378 | deferred-call path |
| tool_search_code | meta-search | {code} JS via openclaw.tools.{search,describe,call} isolated subprocess | required: code; strict: none | src/agents/tool-search.ts:263 | code-mode control |
| cron (MCP serve id) | serve-alias | createCronTool + creatorAllowlist[{automations}] | required: n/a; strict: none | src/mcp/openclaw-tools-serve.ts:71 | stdio serve; default set [cron] |
| openclaw (MCP serve id) | serve-alias | createSystemAgentTool surface/approval passthrough | required: n/a; strict: none | src/mcp/openclaw-tools-serve.ts:61 | per-run approval via MCP config |
| (dynamic) plugin tools | plugin | arbitrary defineTool schemas (registerTool sessions/extensions/types.ts:1258; defineTool :563); resolveJsonSchemaForTool passthrough | required: per-tool; strict: none | src/plugins/tools.ts:289-322; src/mcp/plugin-tools-serve.ts; plugin-tools-handlers.ts:59 | optional needs allowlist; cron inbound alias; manifest precedence |
Row count: 68 (lane header claimed 65; verbatim table contains 68 — 64 unique names incl. openclaw delegate/system-agent twins + 2 MCP serve aliases + 1 dynamic-plugin row + 4 meta-search rows; worker twins folded into canonical rows).

Key spec inputs for the strict translation layer: (1) NO per-tool strict flag exists — analogue is closed TypeBox schemas (additionalProperties:false) + Value.Check; (2) required fields are TypeBox non-Optional props (only web_search uses JSON-Schema required:[query]); (3) approval model = before-tool-call hooks (deny/report) + exec ask + owner-only gateway list + plugin sideEffecting meta; (4) only per-tool transport knob is getExecutionTimeoutMs; no per-tool streaming flag.
