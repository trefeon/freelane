<script>
  import { onMount } from "svelte";
  import { Play, Square } from "@lucide/svelte";
  import PageShell from "../components/PageShell.svelte";
  import Card from "../components/Card.svelte";
  import Button from "../components/Button.svelte";
  import Alert from "../components/Alert.svelte";
  import { fetchAPI, csrfHeader } from "../api/client.js";
  import { adminApi, playgroundChat } from "../api/paths.js";
  import { getEnvValue } from "../utils/env.js";
  import { tr } from "../i18n.js";
  import { recordPageVisit } from "../stores/pageState.js";

  /**
   * Playground — one prompt through the real chat pipeline (lane era, S4).
   *
   * POST /admin/playground/chat runs the prompt through the REAL
   * /v1/chat/completions handler with streaming forced, so a lane model can
   * be exercised end to end from the dashboard (backend/internal/admin/
   * admin.go handlePlaygroundChat). The route is gated server-side by
   * DEVTOOLS_ENABLED; this page mirrors the gate as a notice and refuses to
   * post while the knob is off.
   *
   * The model list is the served lane catalog (GET /admin/api/lanes): every
   * id a client can send — canonical and alias — is offered; free text stays
   * legal so a refused id can be probed for its error envelope.
   */
  let loading = $state(true);
  let error = $state("");
  let devToolsEnabled = $state(false);
  let modelOptions = $state([]);

  let model = $state("");
  let prompt = $state("");
  let running = $state(false);
  let output = $state("");
  let reasoning = $state("");
  let errorMsg = $state("");
  let servedModel = $state("");
  let elapsedMs = $state(0);
  let abortCtl = null;

  // DEVTOOLS_ENABLED from the effective config snapshot first, the .env
  // export as the fallback for older payloads (same read as the config
  // catalog serves).
  function devToolsOn(cfgRes) {
    const effective = cfgRes?.effective;
    if (Array.isArray(effective)) {
      const row = effective.find((kv) => kv?.key === "DEVTOOLS_ENABLED");
      if (row !== undefined) {
        const v = String(row.value ?? "").toLowerCase();
        return v === "true" || v === "1";
      }
    }
    const raw = (
      getEnvValue(cfgRes?.env_content || "", "DEVTOOLS_ENABLED") || ""
    ).toLowerCase();
    return raw === "true" || raw === "1";
  }

  async function load() {
    loading = true;
    try {
      const [cfgRes, lanesRes] = await Promise.all([
        fetchAPI(adminApi.config),
        fetchAPI(adminApi.lanes),
      ]);
      devToolsEnabled = devToolsOn(cfgRes);
      const opts = [];
      for (const lane of lanesRes?.lanes ?? []) {
        for (const m of lane.models ?? []) {
          if (m.id) opts.push(m.id);
          if (m.alias) opts.push(m.alias);
        }
      }
      modelOptions = opts;
      if (!model && opts.length > 0) model = opts[0];
      error = "";
    } catch (e) {
      error = e.message || $tr("Failed to load the playground");
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    recordPageVisit("playground");
    load();
  });

  async function run(e) {
    e.preventDefault();
    const text = prompt.trim();
    const mdl = model.trim();
    if (!text || !mdl || running) return;
    running = true;
    output = "";
    reasoning = "";
    errorMsg = "";
    servedModel = "";
    elapsedMs = 0;
    const started = performance.now();
    const ctrl = new AbortController();
    abortCtl = ctrl;
    try {
      const res = await fetch(playgroundChat, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "text/event-stream",
          ...csrfHeader("POST"),
        },
        body: JSON.stringify({ model: mdl, prompt: text, stream: true }),
        signal: ctrl.signal,
      });
      servedModel = res.headers.get("X-Freelane-Served-Model") || "";
      if (!res.ok) {
        const bodyText = await res.text().catch(() => "");
        let msg = bodyText;
        try {
          const parsed = JSON.parse(bodyText);
          msg = parsed?.message || parsed?.error || bodyText;
        } catch {
          // Plain-text refusal body: keep it verbatim.
        }
        throw new Error(msg || `HTTP ${res.status}`);
      }
      // The answer is an OpenAI chat-completions SSE stream (the gateway
      // forces stream:true on the lane path); accumulate every content
      // delta, keep reasoning deltas out of the answer text.
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let idx;
        while ((idx = buf.indexOf("\n\n")) >= 0) {
          const frame = buf.slice(0, idx);
          buf = buf.slice(idx + 2);
          for (const line of frame.split("\n")) {
            if (!line.startsWith("data:")) continue;
            const payload = line.slice(5).trim();
            if (!payload || payload === "[DONE]") continue;
            try {
              const delta = JSON.parse(payload)?.choices?.[0]?.delta ?? {};
              if (delta.content) output += delta.content;
              if (delta.reasoning_content) reasoning += delta.reasoning_content;
            } catch {
              // Keepalive/comment frames are not JSON; ignore them.
            }
          }
        }
      }
    } catch (err) {
      if (err?.name !== "AbortError")
        errorMsg = err?.message || $tr("Request failed");
    } finally {
      running = false;
      abortCtl = null;
      elapsedMs = Math.round(performance.now() - started);
    }
  }

  function stop() {
    abortCtl?.abort();
  }
</script>

<PageShell
  crumb="freelane / Admin / playground.conf"
  title={$tr("Playground")}
  description={$tr(
    "Send one prompt through the real chat pipeline and watch the lane answer stream back.",
  )}
  {loading}
  {error}
  onRetry={load}
>
  {#if !devToolsEnabled}
    <Alert tone="warning" title={$tr("Dev tools are disabled")}>
      {$tr(
        "Set DEVTOOLS_ENABLED=true (Settings → Logging & Diagnostics, or the environment) to enable the playground. A direct POST is refused server-side while the knob is off.",
      )}
    </Alert>
  {:else}
    <Card title={$tr("Chat probe")}>
      <form class="flex flex-col gap-4" onsubmit={run}>
        <div class="flex flex-col gap-1.5">
          <label
            for="pg-model"
            class="text-xs font-semibold text-[var(--fp-muted)]"
            >{$tr("Model")}</label
          >
          <input
            id="pg-model"
            type="text"
            class="fp-input fp-mono"
            list="pg-models"
            bind:value={model}
            placeholder={$tr("lane/model-id")}
            autocomplete="off"
            disabled={running}
          />
          <datalist id="pg-models">
            {#each modelOptions as opt (opt)}
              <option value={opt}></option>
            {/each}
          </datalist>
        </div>
        <div class="flex flex-col gap-1.5">
          <label
            for="pg-prompt"
            class="text-xs font-semibold text-[var(--fp-muted)]"
            >{$tr("Prompt")}</label
          >
          <textarea
            id="pg-prompt"
            class="fp-input fp-mono min-h-[96px]"
            bind:value={prompt}
            placeholder={$tr("ping")}
            disabled={running}></textarea>
        </div>
        <div class="flex items-center gap-2">
          <Button type="submit" variant="primary" loading={running}>
            <Play size={15} />
            {$tr("Run")}
          </Button>
          {#if running}
            <Button variant="secondary" onclick={stop}>
              <Square size={14} />
              {$tr("Stop")}
            </Button>
          {/if}
          {#if elapsedMs > 0 && !running}
            <span class="fp-num text-xs text-[var(--fp-dim)]"
              >{$tr("{ms}ms", { ms: elapsedMs })}</span
            >
          {/if}
          {#if servedModel}
            <span
              class="fp-num text-[11px] text-[var(--fp-muted)] truncate"
              title={$tr("Served by the lane's own model id")}
              >{$tr("served: {model}", { model: servedModel })}</span
            >
          {/if}
        </div>
      </form>
    </Card>

    {#if errorMsg}
      <Alert tone="error" title={$tr("Request failed")}>{errorMsg}</Alert>
    {/if}

    {#if output || reasoning || running}
      <Card title={$tr("Output")}>
        {#if reasoning}
          <p
            class="mb-3 whitespace-pre-wrap break-words font-mono text-[11px] text-[var(--fp-dim)] max-h-40 overflow-y-auto"
            aria-label={$tr("Reasoning")}
          >
            {reasoning}
          </p>
        {/if}
        <div
          class="fp-inset p-3 whitespace-pre-wrap break-words font-mono text-xs text-[var(--fp-text)] min-h-[96px]"
          aria-live="polite"
          data-testid="pg-output"
        >
          {output || (running ? $tr("…") : "")}
        </div>
      </Card>
    {/if}
  {/if}
</PageShell>
