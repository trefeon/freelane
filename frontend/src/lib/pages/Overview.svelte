<script>
  /**
   * Overview — the keyless lane summary (lane era, S4).
   *
   * Data: GET /admin/api/lanes (lane identity + served catalog) and
   * GET /admin/api/usage?range=24h (traffic KPIs and the per-lane request
   * counts joined through each model's wire id). The pooled-era cards
   * (accounts, cooldown, maturity, announcements) died with their backend
   * in the Freebuff removal — nothing on this page reads a dead endpoint.
   */
  import { onMount } from "svelte";
  import { SvelteMap } from "svelte/reactivity";
  import PageShell from "../components/PageShell.svelte";
  import KpiGrid from "../components/KpiGrid.svelte";
  import ApiKeysEditor from "../components/ApiKeysEditor.svelte";
  import Card from "../components/Card.svelte";
  import CopyButton from "../components/CopyButton.svelte";
  import StaleBadge from "../components/StaleBadge.svelte";
  import { fetchAPI } from "../api/client.js";
  import { adminApi } from "../api/paths.js";
  import {
    createQueryStore,
    readColdCache,
    writeColdCache,
  } from "../stores/query.js";
  import { tr } from "../i18n.js";
  import { recordPageVisit } from "../stores/pageState.js";
  import { formatTime, parseLogFields } from "../utils/format.js";

  let data = $state(null);
  let loading = $state(true);
  let error = $state("");

  // ── Recent errors (one-shot logs fetch per mount; failures hide the
  // section silently) ──
  const ERROR_MESSAGES = new Set([
    "request failed",
    "chat request refused",
    "messages request refused",
    "responses request refused",
    "rate limit exceeded",
  ]);
  let recentErrors = $state([]);
  function isErrorEntry(e) {
    if (!e) return false;
    if (e.level === "error") return true;
    if (ERROR_MESSAGES.has(e.message)) return true;
    if (e.message === "chat trace") {
      // Client-canceled rows (error=client_canceled) are disconnects, not
      // failures — they stay out of the recent-errors list.
      let failed = false;
      let canceled = false;
      for (const f of parseLogFields(e.fields)) {
        if (f.key === "status" && f.value === "error") failed = true;
        if (f.key === "error" && f.value === "client_canceled") canceled = true;
      }
      if (failed && !canceled) return true;
    }
    return false;
  }
  function errorDetail(e) {
    const parsed = parseLogFields(e.fields);
    if (parsed.length === 0) return "";
    const pref =
      parsed.find((f) => f.key === "error" || f.key === "reason") ?? parsed[0];
    return pref.value ? `${pref.key}=${pref.value}` : pref.key;
  }
  async function fetchRecentErrors() {
    try {
      const res = await fetchAPI(adminApi.logs);
      const entries = res?.entries ?? [];
      // Entries arrive newest-first; keep the 5 most recent error-ish ones.
      recentErrors = entries.filter(isErrorEntry).slice(0, 5);
    } catch {
      recentErrors = [];
    }
  }

  // Shared query store owns the poll loop, visibility gating and backoff.
  // The lanes payload is static for the process lifetime; the usage side
  // moves, so the 15s cadence stays. Usage is a secondary read: when it
  // fails alone the lane summary still renders (KPIs read "—").
  const overviewQuery = createQueryStore({
    intervalMs: 15000,
    fetchFull: async (signal) => {
      const [lanesRes, usageRes] = await Promise.allSettled([
        fetchAPI(adminApi.lanes, { signal }),
        fetchAPI(`${adminApi.usage}?range=24h`, { signal }),
      ]);
      if (lanesRes.status === "rejected") throw lanesRes.reason;
      return {
        lanes: lanesRes.value,
        usage: usageRes.status === "fulfilled" ? usageRes.value : null,
      };
    },
  });
  const overviewStale = overviewQuery.stale;

  // R3 cold render: paint the last snapshot instantly with a stale badge
  // instead of a skeleton; a confirmed pass rewrites the cache.
  let seededAt = $state(0);
  {
    const cached = readColdCache("overview");
    const v = cached?.value;
    if (v && Array.isArray(v.lanes?.lanes)) {
      if (overviewQuery.seed(v)) seededAt = cached.savedAt;
    }
  }
  onMount(() => {
    recordPageVisit("overview");
    fetchRecentErrors();
    const releaseQuery = overviewQuery.ensure();
    const unsubData = overviewQuery.data.subscribe((v) => {
      if (!v) return;
      data = v;
      loading = false;
      error = "";
      writeColdCache("overview", v);
    });
    const unsubError = overviewQuery.error.subscribe((e) => {
      if (e) {
        error = e;
        loading = false;
      }
    });
    return () => {
      unsubData?.();
      unsubError?.();
      releaseQuery?.();
    };
  });

  function retry() {
    error = "";
    loading = true;
    overviewQuery.refresh();
  }

  let laneRows = $derived(data?.lanes?.lanes ?? []);
  let modelCount = $derived(
    laneRows.reduce((n, l) => n + (l.models?.length ?? 0), 0),
  );

  // Usage entries record the lane's OWN wire id (server/lane.go: recordUsage
  // gets the ModelDef id), so the per-lane join maps every served id
  // (canonical, alias, wire id) back to its lane.
  let modelToLane = $derived.by(() => {
    const map = new SvelteMap();
    for (const lane of laneRows) {
      for (const m of lane.models ?? []) {
        map.set(m.id, lane.id);
        if (m.upstream_id) map.set(m.upstream_id, lane.id);
        if (m.alias) map.set(m.alias, lane.id);
      }
    }
    return map;
  });
  let laneStats = $derived.by(() => {
    const map = new SvelteMap();
    for (const e of data?.usage?.entries ?? []) {
      const lane = modelToLane.get(e.model ?? "");
      if (!lane) continue;
      const cur = map.get(lane) ?? { requests: 0, tokens: 0 };
      cur.requests += 1;
      cur.tokens +=
        Number(e.total ?? 0) || Number(e.input ?? 0) + Number(e.output ?? 0);
      map.set(lane, cur);
    }
    return map;
  });
  let totals = $derived(data?.usage?.totals ?? null);
  let usageOk = $derived(data?.usage != null);
  function fmt(n) {
    const v = Number(n);
    return Number.isFinite(v) ? v.toLocaleString() : "—";
  }

  // Dynamic Base URL follows the browser's current host (VPS IP, domain, VPN
  // reverse proxy); the gateway serves the same host it answered on.
  let dynamicBaseURL = $derived.by(() => {
    if (typeof window !== "undefined" && window.location.host) {
      return `${window.location.protocol}//${window.location.host}/v1`;
    }
    return "http://127.0.0.1:3457/v1";
  });
</script>

<PageShell
  crumb="freelane / Admin / overview.conf"
  title={$tr("Overview")}
  description={$tr("Keyless lanes, served catalog, and recent traffic")}
  {loading}
  {error}
  onRetry={retry}
>
  {#snippet actions()}
    {#if data}
      {#if $overviewStale}
        <StaleBadge savedAt={seededAt} />
      {/if}
      <span class="fp-num text-xs text-[var(--fp-dim)]" data-testid="lane-count"
        >{$tr("{n} lanes", { n: laneRows.length })}</span
      >
    {/if}
  {/snippet}

  {#if data}
    <KpiGrid
      items={[
        {
          label: $tr("Lanes"),
          value: laneRows.length,
          hint: $tr("registered keyless upstreams"),
          tone: laneRows.length > 0 ? "good" : "default",
        },
        {
          label: $tr("Served models"),
          value: modelCount,
          hint: $tr("advertised on /v1/models"),
        },
        {
          label: $tr("Requests (24h)"),
          value: usageOk ? fmt(totals?.requests) : "—",
          hint: usageOk
            ? $tr("served in the last 24 hours")
            : $tr("usage log unavailable"),
        },
        {
          label: $tr("Tokens (24h)"),
          value: usageOk
            ? fmt(Number(totals?.input ?? 0) + Number(totals?.output ?? 0))
            : "—",
          hint: usageOk
            ? $tr("prompt + completion tokens")
            : $tr("usage log unavailable"),
        },
      ]}
    />

    <Card title={$tr("Keyless lanes")} pad="none">
      {#if laneRows.length === 0}
        <div class="px-5 py-6">
          <p class="text-sm text-[var(--fp-muted)]">
            {$tr(
              "No lanes are registered — the gateway refuses every model until one is. A boot with a malformed built-in lane aborts instead, so this is the empty-table state.",
            )}
          </p>
        </div>
      {:else}
        <!-- Desktop: table (lg+); below lg the stacked cards take over. -->
        <div class="hidden lg:block overflow-x-auto">
          <table class="fp-table w-full table-fixed">
            <caption class="sr-only"
              >{$tr(
                "Registered lanes — endpoint, served models and last-24h traffic",
              )}</caption
            >
            <thead>
              <tr>
                <th scope="col" class="w-full">{$tr("Lane")}</th>
                <th scope="col" class="w-[260px] whitespace-nowrap"
                  >{$tr("Endpoint")}</th
                >
                <th scope="col" class="w-[1%] whitespace-nowrap text-right"
                  >{$tr("Models")}</th
                >
                <th scope="col" class="w-[1%] whitespace-nowrap text-right"
                  >{$tr("Requests (24h)")}</th
                >
                <th scope="col" class="w-[1%] whitespace-nowrap text-right"
                  >{$tr("Tokens (24h)")}</th
                >
              </tr>
            </thead>
            <tbody>
              {#each laneRows as lane (lane.id)}
                {@const st = laneStats.get(lane.id)}
                <tr>
                  <td class="w-full min-w-0">
                    <div class="flex items-center gap-1.5 flex-wrap">
                      <strong
                        class="fp-mono text-xs font-semibold text-[var(--fp-text)]"
                        >{lane.id}</strong
                      >
                      {#if lane.direct_only}
                        <span
                          class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-warning)]/30 bg-[var(--fp-warning)]/10 text-[10px] font-mono uppercase tracking-wider text-[var(--fp-warning)]"
                          title={$tr(
                            "Direct-only lane: it cannot ride a relay or proxy egress",
                          )}>{$tr("direct")}</span
                        >
                      {/if}
                    </div>
                  </td>
                  <td class="w-[260px]">
                    <div class="flex items-center gap-1.5 min-w-0">
                      <code
                        class="fp-num text-[11px] text-[var(--fp-muted)] truncate"
                        title={lane.base_url}>{lane.base_url}</code
                      >
                      <CopyButton
                        text={lane.base_url}
                        label={$tr("Copy lane endpoint")}
                        iconOnly
                      />
                    </div>
                  </td>
                  <td
                    class="w-[1%] whitespace-nowrap text-right fp-num text-xs"
                  >
                    {lane.models?.length ?? 0}
                  </td>
                  <td
                    class="w-[1%] whitespace-nowrap text-right fp-num text-xs"
                  >
                    {st ? fmt(st.requests) : "0"}
                  </td>
                  <td
                    class="w-[1%] whitespace-nowrap text-right fp-num text-xs"
                  >
                    {st ? fmt(st.tokens) : "0"}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>

        <!-- Stacked cards (< lg): same rows, same facts. -->
        <ul class="lg:hidden divide-y divide-[var(--fp-border)]">
          {#each laneRows as lane (lane.id)}
            {@const st = laneStats.get(lane.id)}
            <li class="p-4 flex flex-col gap-2">
              <div class="flex items-center gap-1.5 flex-wrap">
                <strong
                  class="fp-mono text-xs font-semibold text-[var(--fp-text)]"
                  >{lane.id}</strong
                >
                {#if lane.direct_only}
                  <span
                    class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-warning)]/30 bg-[var(--fp-warning)]/10 text-[10px] font-mono uppercase tracking-wider text-[var(--fp-warning)]"
                    >{$tr("direct")}</span
                  >
                {/if}
              </div>
              <div class="flex items-center gap-1.5 min-w-0">
                <code
                  class="fp-num text-[11px] text-[var(--fp-muted)] truncate"
                  title={lane.base_url}>{lane.base_url}</code
                >
                <CopyButton
                  text={lane.base_url}
                  label={$tr("Copy lane endpoint")}
                  iconOnly
                />
              </div>
              <div
                class="flex flex-wrap gap-x-4 gap-y-1 fp-num text-[11px] text-[var(--fp-muted)]"
              >
                <span
                  >{$tr("Models")}
                  <span class="text-[var(--fp-text)]"
                    >{lane.models?.length ?? 0}</span
                  ></span
                >
                <span
                  >{$tr("Requests (24h)")}
                  <span class="text-[var(--fp-text)]"
                    >{st ? fmt(st.requests) : "0"}</span
                  ></span
                >
                <span
                  >{$tr("Tokens (24h)")}
                  <span class="text-[var(--fp-text)]"
                    >{st ? fmt(st.tokens) : "0"}</span
                  ></span
                >
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </Card>

    <!-- Universal Client Integration & Endpoints Card (Always Available) -->
    <section aria-label="Client integration">
      <div
        class="flex flex-col items-start gap-1 sm:flex-row sm:items-center sm:justify-between mb-3"
      >
        <h2 class="text-lg font-semibold text-[var(--fp-text)]">
          {$tr("Client Integration")}
        </h2>
        <span class="text-xs font-mono text-[var(--fp-muted)]"
          >OpenAI & Anthropic Compatible</span
        >
      </div>

      <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
        <!-- Gateway Base URL -->
        <Card
          title={$tr("Gateway Base URL")}
          description={$tr(
            "Universal base endpoint for any OpenAI or Anthropic client, SDK, or CLI tool.",
          )}
        >
          <div class="flex items-center gap-2">
            <div class="fp-inset flex-1 px-3 py-2 overflow-x-auto">
              <code
                class="fp-num text-xs text-[var(--fp-text)] font-mono font-medium"
                >{dynamicBaseURL}</code
              >
            </div>
            <CopyButton text={dynamicBaseURL} label={$tr("Copy URL")} />
          </div>
          <p class="mt-3 text-xs text-[var(--fp-muted)]">
            {$tr(
              "Authentication: put a Client API Key in the Authorization header when API_KEYS is set; an unset API_KEYS keeps the gateway open. Model ids are the served catalog above.",
            )}
          </p>
        </Card>

        <!-- Supported Protocols & Routes -->
        <Card
          title={$tr("Supported Wire Protocols")}
          description={$tr(
            "Dual-protocol translation handled transparently by the gateway.",
          )}
        >
          <div class="space-y-2">
            <div
              class="fp-inset px-3 py-2 flex items-center justify-between gap-2 text-xs"
            >
              <div class="flex items-center gap-2 min-w-0">
                <span
                  class="px-1.5 py-0.5 rounded bg-[var(--fp-surface)] border border-[var(--fp-border)] font-mono text-[10px] text-[var(--fp-accent)]"
                  >OpenAI</span
                >
                <span class="font-mono text-[var(--fp-text)] min-w-0 break-all"
                  >POST /v1/chat/completions</span
                >
              </div>
              <span class="text-[var(--fp-dim)] text-[11px] shrink-0"
                >Cursor, Aider, OMP</span
              >
            </div>
            <div
              class="fp-inset px-3 py-2 flex items-center justify-between gap-2 text-xs"
            >
              <div class="flex items-center gap-2 min-w-0">
                <span
                  class="px-1.5 py-0.5 rounded bg-[var(--fp-surface)] border border-[var(--fp-border)] font-mono text-[10px] text-[var(--fp-text)]"
                  >Anthropic</span
                >
                <span class="font-mono text-[var(--fp-text)] min-w-0 break-all"
                  >POST /v1/messages</span
                >
              </div>
              <span class="text-[var(--fp-dim)] text-[11px] shrink-0"
                >Claude Code, Cline</span
              >
            </div>
          </div>
        </Card>
      </div>

      <div class="mt-4">
        <ApiKeysEditor />
      </div>
    </section>

    {#if recentErrors.length > 0}
      <Card title={$tr("Recent errors")}>
        {#snippet footer()}
          <a
            href="#activity"
            class="text-xs text-[var(--fp-accent)] hover:underline"
          >
            {$tr("Open Activity")}
          </a>
        {/snippet}
        <ul class="flex flex-col gap-2">
          {#each recentErrors as e, i (i)}
            <li
              class="flex flex-col gap-0.5 border-b border-[var(--fp-border)] pb-2 last:border-0 last:pb-0 sm:flex-row sm:flex-wrap sm:items-baseline sm:gap-x-3"
            >
              <span class="fp-num shrink-0 text-[11px] text-[var(--fp-dim)]"
                >{formatTime(e.time)}</span
              >
              <span class="min-w-0 break-words text-xs text-[var(--fp-text)]"
                >{e.message}</span
              >
              {#if errorDetail(e)}
                <span
                  class="min-w-0 flex-1 truncate font-mono text-[11px] text-[var(--fp-muted)]"
                  title={errorDetail(e)}>{errorDetail(e)}</span
                >
              {/if}
            </li>
          {/each}
        </ul>
      </Card>
    {/if}
  {/if}
</PageShell>
