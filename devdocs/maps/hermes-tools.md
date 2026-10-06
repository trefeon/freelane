# Hermes built-in tool mapping (98 rows)

Source: reference/agents/hermes-agent. Roots: tools/registry.py:421 (ToolRegistry) + :992 (singleton),
discovery :95, model_tools.py:213, core toolsets toolsets.py:11-40, managed_tool_gateway.py:1 (credentials-only, NOT a tool).
Strict finding: no top-level additionalProperties:false / strict:true anywhere in model schemas; nested only
(skill_manage ops false @skill_manager_tool.py:845, connectors items false @connectors/tool.py:91,
browser_cdp params true @browser_cdp_tool.py:363, kanban metadata true @kanban_tools_schemas.py:230,
mcp passthrough true @mcp_tool_schema.py:200). required is soft except discord-runtime / kanban-require / computer_use-action.
gateway/ and tui_gateway/ define no model tools.

| tool | kind | params | required-strict | source | notes |
|---|---|---|---|---|---|
| read_file | file | [path] | required: path; strict: none | tools/file_tools.py:1327 | check_fn file reqs; dynamic schema overrides |
| write_file | file | [path, content] | required: path+content; strict: none | tools/file_tools.py:1328 | write guards |
| patch | file | [path, old, new] | required: patch body; strict: none | tools/file_tools.py:1351 | V4A patch mode override for OpenAI-family mains |
| search_files | file | [pattern] | required: none; strict: none | tools/file_tools.py:1352 | — |
| terminal | terminal | [command] | required: command; strict: none | tools/terminal_tool.py:1412 | approval-gated |
| process_manage | terminal | [action] | required: none; strict: none | tools/process_registry.py:2388 | no check_fn |
| execute_code | code-exec | [code] | required: code; strict: none | tools/code_execution_tool.py:917 | sandboxed |
| delegate_task | delegate | [] inline | required: none; strict: none | tools/delegate_tool.py:711 | inline dispatch |
| web_search | web | [query] | required: query; strict: none | tools/web_tools.py:498 | needs web API key |
| web_extract | web | [urls] | required: urls; strict: none | tools/web_tools.py:504 | markdown, max 5 urls |
| x_search | web | [query] | required: query; strict: none | tools/x_search_tool.py:339 | requires XAI_API_KEY |
| vision_analyze | vision | [image_url, question] | required: image_url+question; strict: none | tools/vision_tools.py:919 | async |
| video_analyze | vision | [video_url, question] | required: video_url+question; strict: none | tools/vision_tools.py:1069 | — |
| image_generate | media-gen | [prompt] | required: prompt; strict: none | tools/image_generation_tool.py:891 | dynamic schema |
| video_generate | media-gen | [prompt] | required: prompt; strict: none | tools/video_generation_tool.py:379 | dynamic schema |
| xai_video_edit | media-gen | [prompt, video_url] | required: prompt+video_url; strict: none | tools/xai_video_tools.py:125 | per-schema |
| xai_video_extend | media-gen | [prompt, video_url, duration?] | required: prompt+video_url; strict: none | tools/xai_video_tools.py:125 | per-schema |
| text_to_speech | audio | [text] | required: text; strict: none | tools/tts_tool.py:569 | — |
| browser_navigate | browser | [url] | required: url; strict: none | tools/browser_tool.py:1335 (schema :460) | must precede other browser_* tools |
| browser_snapshot | browser | [full?] | required: none; strict: none | tools/browser_tool.py:1335 (schema :474) | a11y tree with ref ids |
| browser_click | browser | [ref] | required: ref; strict: none | tools/browser_tool.py:1335 (schema :489) | — |
| browser_type | browser | [ref, text] | required: ref+text; strict: none | tools/browser_tool.py:1335 (schema :503) | secret redaction for display |
| browser_scroll | browser | [direction] | required: none; strict: none | tools/browser_tool.py:1335 (schema :520) | — |
| browser_back | browser | [] | required: none; strict: none | tools/browser_tool.py:1335 (schema :533) | — |
| browser_press | browser | [key] | required: key; strict: none | tools/browser_tool.py:1335 (schema :540) | — |
| browser_get_images | browser | [] | required: none; strict: none | tools/browser_tool.py:1335 (schema :554) | feeds vision tool |
| browser_vision | browser | [question] | required: none; strict: none | tools/browser_tool.py:1335 (schema :561) | screenshot + aux vision fallback |
| browser_console | browser | [expression?] | required: none; strict: none | tools/browser_tool.py:1335 (schema :580) | console + JS eval |
| browser_cdp | browser | [method] | required: method; strict: nested params true only | tools/browser_cdp_tool.py:396 | nested-strict finding @:363 |
| browser_dialog | browser | [action] | required: action; strict: none | tools/browser_dialog_tool.py:101 | — |
| browser_exec | browser | [code] | required: code; strict: none | tools/browser_use_cli.py:790 | replaces other browser tools |
| browser_vault_list | browser-secret | [] | required: none; strict: none | tools/browser_vault_tool.py:697 | — |
| browser_vault_unlock | browser-secret | [backend] | required: backend; strict: none | tools/browser_vault_tool.py:706 | — |
| browser_vault_save_login | browser-secret | [] | required: login fields; strict: none | tools/browser_vault_tool.py:715 | — |
| browser_vault_enter_code | browser-secret | [code] | required: code; strict: none | tools/browser_vault_tool.py:724 | — |
| browser_vault_fill | browser-secret | [handle] | required: handle; strict: none | tools/browser_vault_tool.py:733 | — |
| todo_list | agent-inline | [] | required: none; strict: none | tools/todo_tool.py:280 | inline |
| memory | agent-inline | [target] | required: target; strict: none | tools/memory_tool.py:364 | write approval |
| session_search | agent-inline | [] | required: none; strict: none | tools/session_search_tool.py:774 | inline |
| clarify | agent-inline | [questions] | required: questions; strict: none | tools/clarify_tool.py:305 | inline |
| message_agent | agent-inline | [target, message] | required: target+message; strict: none | tools/inline_tool_executors.py:183 | UNREGISTERED — no registry entry |
| cronjob_manage | schedule | [action] | required: action; strict: none | tools/cronjob_tools.py:1137 | durable |
| computer_use | device | [action] | required: action (hard); strict: none | tools/computer_use_tool.py:13 | gated |
| manage_connections | connectors | [] | required: none; strict: nested items false only | tools/connectors/tool.py:111 | nested-strict finding @:91 |
| skills_list | skills | [] | required: none; strict: none | tools/skills_tool.py:686 | — |
| skill_view | skills | [name] | required: name; strict: none | tools/skills_tool.py:714 | — |
| skill_manage | skills | [operations] | required: operations; strict: nested ops false only | tools/skill_manager_tool.py:916 | nested-strict finding @:845 |
| kanban_show | coordination | [task_id] | required: task_id; strict: none | tools/kanban_tools.py:1035 | full task state |
| kanban_list | coordination | [include_archived?, limit?] | required: none; strict: none | tools/kanban_tools.py:1035 | orchestrator-gated |
| kanban_complete | coordination | [task_id, summary/result, metadata?] | required: task_id+summary/result; strict: nested metadata true only | tools/kanban_tools.py:1035 | goal-gated; nested-strict @kanban_tools_schemas.py:230 |
| kanban_block | coordination | [task_id, reason, kind?] | required: task_id+reason; strict: none | tools/kanban_tools.py:1035 | — |
| kanban_request_review | coordination | [task_id, summary] | required: task_id+summary; strict: none | tools/kanban_tools.py:1035 | review phase handoff |
| kanban_request_changes | coordination | [task_id, reason] | required: task_id+reason; strict: none | tools/kanban_tools.py:1035 | reviewer-owned return |
| kanban_heartbeat | coordination | [task_id] | required: task_id; strict: none | tools/kanban_tools.py:1035 | claim TTL extend |
| kanban_comment | coordination | [task_id, comment] | required: task_id; strict: none | tools/kanban_tools.py:1035 | no delegated-child mutation |
| kanban_attach | coordination | [task_id, file-b64] | required: task_id; strict: none | tools/kanban_tools.py:1035 | inline base64 attach |
| kanban_attach_url | coordination | [task_id, url] | required: task_id+url; strict: none | tools/kanban_tools.py:1035 | — |
| kanban_attachments | coordination | [task_id] | required: task_id; strict: none | tools/kanban_tools.py:1035 | list attachments |
| kanban_create | coordination | [title, ...] | required: title; strict: none | tools/kanban_tools.py:1035 | — |
| kanban_unblock | coordination | [task_id] | required: task_id; strict: none | tools/kanban_tools.py:1035 | — |
| kanban_link | coordination | [task_id, parent?] | required: task_id; strict: none | tools/kanban_tools.py:1035 | parent/child link |
| discord | messaging | [action] | required: action (runtime); strict: none | tools/discord_tool.py:627 | core actions; runtime bot token required |
| discord_admin | messaging | [action] | required: action (runtime); strict: none | tools/discord_tool.py:627 | admin actions; runtime-required |
| feishu_doc_read | docs | [doc_token] | required: doc_token; strict: none | tools/feishu_doc_tool.py:67 | — |
| feishu_drive_list_comments | docs | [file_token] | required: file_token; strict: none | tools/feishu_drive_tool.py:192 | whole-doc or quoted |
| feishu_drive_list_comment_replies | docs | [file_token, comment_id] | required: file_token+comment_id; strict: none | tools/feishu_drive_tool.py:192 | — |
| feishu_drive_reply_comment | docs | [file_token, comment_id, content] | required: all; strict: none | tools/feishu_drive_tool.py:192 | local quoted-text threads |
| feishu_drive_add_comment | docs | [file_token, content] | required: file_token+content; strict: none | tools/feishu_drive_tool.py:192 | whole-doc fallback |
| yb_query_group_info | messaging | [group?] | required: none; strict: none | tools/yuanbao_tools.py:492 (schema :281) | Yuanbao group info |
| yb_query_group_members | messaging | [group?] | required: none; strict: none | tools/yuanbao_tools.py:492 (schema :302) | for @mention lookup |
| yb_send_dm | messaging | [user, message, media?] | required: user+message; strict: none | tools/yuanbao_tools.py:492 (schema :349) | auto user lookup |
| yb_search_sticker | messaging | [keyword] | required: keyword; strict: none | tools/yuanbao_tools.py:492 (schema :417) | sticker catalogue |
| yb_send_sticker | messaging | [sticker_id/name] | required: sticker ref; strict: none | tools/yuanbao_tools.py:492 (schema :448) | call search first |
| ha_list_entities | smart-home | [domain?, area?] | required: none; strict: none | tools/homeassistant_tool.py:335 | — |
| ha_get_state | smart-home | [entity_id] | required: entity_id; strict: none | tools/homeassistant_tool.py:335 | full attributes |
| ha_list_services | smart-home | [domain?] | required: none; strict: none | tools/homeassistant_tool.py:335 | action discovery |
| ha_call_service | smart-home | [domain, service] | required: domain+service; strict: none | tools/homeassistant_tool.py:335 | device control |
| spotify_playback | media-platform-plugin | [action] | required: action; strict: none | plugins/spotify/tools.py:292 | action-defaulted dispatcher |
| spotify_devices | media-platform-plugin | [action] | required: none (action default list); strict: none | plugins/spotify/tools.py:292 | list/transfer |
| spotify_queue | media-platform-plugin | [action] | required: none (action default get); strict: none | plugins/spotify/tools.py:292 | get/add |
| spotify_search | media-platform-plugin | [query] | required: query; strict: none | plugins/spotify/tools.py:292 | type-filtered |
| spotify_playlists | media-platform-plugin | [action] | required: none (action default list); strict: none | plugins/spotify/tools.py:292 | list/get/create/add/remove/update |
| spotify_albums | media-platform-plugin | [action] | required: action-defaulted; strict: none | plugins/spotify/tools.py:292 | — |
| spotify_library | media-platform-plugin | [kind, action] | required: kind+action; strict: none | plugins/spotify/tools.py:292 | — |
| read_terminal | desktop-ui | [] | required: none; strict: none | tools/read_terminal_tool.py:73 | inline |
| close_terminal | desktop-ui | [process_id] | required: process_id; strict: none | tools/close_terminal_tool.py:46 | — |
| desktop_preview | desktop-ui | [action] | required: action; strict: none | tools/preview_tool.py:72 | — |
| drive_preview | desktop-ui | [action] | required: action; strict: none | tools/drive_preview_tool.py:134 | inline |
| annotate_preview | desktop-ui | [] | required: none; strict: none | tools/annotate_preview_tool.py:87 | — |
| read_window_below | desktop-ui | [] | required: none; strict: none | tools/read_window_tool.py:42 | per-schema |
| focus_pane | desktop-ui | [pane] | required: pane; strict: none | tools/focus_pane_tool.py:24 | — |
| react_to_message | desktop-ui | [emoji] | required: emoji; strict: none | tools/react_to_message_tool.py:112 | — |
| gui_tour | desktop-ui | [action] | required: action; strict: none | tools/tour_tool.py:139 | — |
| show_tip | desktop-ui | [text, selector] | required: text; strict: none | tools/tip_tool.py:77 | — |
| apply_layout | desktop-ui | [preset] | required: preset; strict: none | tools/apply_layout_tool.py:46 | REGISTERED but UNEXPOSED |
| desktop_project | project | [action] | required: action; strict: none | tools/project_tools.py:136 | named workspaces |
| mcp-<server>-<tool> | mcp | dynamic per-server passthrough | required: per-server; strict: nested passthrough true only | tools/mcp_tool_registration.py:346 | dynamic registration; nested-strict @mcp_tool_schema.py:200 |
| send_message | NON-TOOL | — | — | tools/send_message_tool.py:22 | NOT a model tool — transport-layer sender, no registry entry |

Row count: 98 (97 registry/plugin/dynamic tools + 1 non-tool note).
Kind taxonomy: file / terminal / code-exec / delegate / web / vision / media-gen / audio / browser(+secret) / agent-inline / schedule / device / connectors / skills / coordination / messaging / smart-home / media-platform-plugin / desktop-ui / project / mcp.
