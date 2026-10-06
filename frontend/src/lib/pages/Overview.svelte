<script>
  /**
   * Overview — live proxy status, KPI row, and at-risk token cards.
   * Data: the overview endpoint (pooled snapshot + token cards), polled every 15s.
   * All KPIs/cards map to real response fields only.
   */
  import { onMount, onDestroy } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import {
    Megaphone,
    Clock,
    X,
    ExternalLink,
    Sparkles,
    ChevronDown,
  } from "@lucide/svelte";
  import PageShell from "../components/PageShell.svelte";
  import KpiGrid from "../components/KpiGrid.svelte";
  import ApiKeysEditor from "../components/ApiKeysEditor.svelte";
  import StatusBadge from "../components/StatusBadge.svelte";
  import StaleBadge from "../components/StaleBadge.svelte";
  import Card from "../components/Card.svelte";
  import CopyButton from "../components/CopyButton.svelte";
  import {
    push as pushToast,
    dismiss as dismissToast,
  } from "../stores/toast.js";
  import { fetchAPI } from "../api/client.js";
  import { adminApi } from "../api/paths.js";
  import {
    createQueryStore,
    readColdCache,
    writeColdCache,
  } from "../stores/query.js";
  import { tr } from "../i18n.js";
  import { recordPageVisit } from "../stores/pageState.js";
  import {
    formatTime,
    formatLocalDate,
    parseLogFields,
  } from "../utils/format.js";
  import { isExhausted, resetTimeFor } from "../utils/tokenStatus.js";
  import { rowKey } from "../utils/rowKey.js";
  let data = $state(null);
  let loading = $state(true);
  let error = $state("");
  // ── Upstream announcements (folded from AnnouncementsBanner.svelte —
  // Overview is its only consumer) ──

  /**
   * AnnouncementsBanner â€” Upstream announcements, notices, peak hour alerts,
   * and live session server broadcasts.
   */
  let notices = $state([]);
  let peakHours = $state(null);
  let loaded = $state(false);
  let folded = new SvelteSet();
  let bannerCollapsed = $state(false);
  // Ticks the peak badge once a second; the backend seeds next_window_in
  // once per fetch, so rendering that string verbatim froze the label.
  let nowMs = $state(Date.now());

  async function loadNotices() {
    try {
      const res = await fetchAPI(adminApi.notices);
      if (res) {
        notices = res.notices || [];
        peakHours = res.peak_hours || null;
      }
    } catch {
      // Non-blocking degradation
    } finally {
      loaded = true;
    }
  }

  // ms until next_window_at; NaN when absent/unparseable so static
  // fixture-style rows keep their next_window_in string.
  function peakMsLeft(p) {
    const at = Date.parse(p?.next_window_at);
    return Number.isNaN(at) ? NaN : at - nowMs;
  }

  function fmtCompact(ms) {
    const s = Math.max(0, Math.floor(ms / 1000));
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    // Weekend gaps run 48h+: days keep the badge readable.
    return (
      (d > 0 ? `${d}d` : "") +
      (h > 0 || d > 0 ? `${h}h` : "") +
      `${m}m${s % 60}s`
    );
  }

  // Live remainder from the absolute timestamp in BOTH states: the backend
  // sets next_window_at to the next transition (window end while in peak,
  // next window start while off-peak), so the same countdown runs either
  // way. Past/missing timestamps fall back to the static string (keeps
  // mocked e2e rows stable).
  const peakLeft = $derived.by(() => {
    const ms = peakMsLeft(peakHours);
    if (Number.isNaN(ms) || ms <= 0) return peakHours?.next_window_in ?? "";
    return fmtCompact(ms);
  });

  // Next transition in the browser's own timezone: toLocaleString renders
  // in local tz automatically, so WIB/CET/etc. owners see their own wall
  // clock instead of doing UTC math. Empty when the timestamp is missing.
  function peakLocal() {
    const at = peakHours?.next_window_at;
    if (!at) return "";
    const d = new Date(at);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleString(undefined, {
      weekday: "short",
      hour: "2-digit",
      minute: "2-digit",
    });
  }

  onMount(() => {
    loadNotices();
    let lastFetch = Date.now();
    const t = setInterval(() => {
      nowMs = Date.now();
      // Window just lapsed either way: re-fetch so the badge flips
      // peak/off-peak at the transition instead of counting below zero.
      if (peakMsLeft(peakHours) <= 0 && nowMs - lastFetch > 30_000) {
        lastFetch = nowMs;
        loadNotices();
      }
    }, 1000);
    return () => clearInterval(t);
  });

  // Fold state per notice: X folds the item into a slim bar (title +
  // unfold chevron) instead of removing it, so a dismissed announcement
  // stays one tap away. Session-scoped; reload restores everything.
  function toggleFold(id) {
    if (folded.has(id)) folded.delete(id);
    else folded.add(id);
  }

  // Issue #322: restart/deploy-only fields (mode, model_count, safe_mode,
  // transient_retries, upstream_sync) and account-stable card fields
  // (email, standing_*, referral_*) ride a once-per-mount full fetch; the
  // 15s hot poll hits ?view=live and merges over the cached static
  // snapshot. A full refresh every ~5min (or when the cache is empty) picks
  // up mid-session changes (trust updates, registry syncs).
  const STATIC_TOP_KEYS = [
    "base_url",
    "mode",
    "models",
    "model_count",
    "safe_mode",
    "transient_retries",
    "fingerprint_rotations",
    "is_default_admin_token",
    "upstream_sync",
  ];
  const STATIC_TOKEN_KEYS = [
    "email",
    "account_id",
    "has_standing",
    "standing_level",
    "standing_label",
    "standing_score",
    "standing_next_level",
    "standing_next_level_at",
    "standing_capped_by",
    "standing_capped_reason",
    "standing_blurb",
    "standing_next_steps",
    "has_referral",
    "referral_code",
    "referral_qualified_count",
    "referral_github_linked",
    "referral_reset_at",
    "pinned_model",
  ];
  let staticPart = null;
  let staticTokensByKey = {};

  // Stable row identity: ../utils/rowKey.js (LB-8, shared with
  // stores/tokens.js) — see the import at the top of this script.
  function pick(obj, keys) {
    const out = {};
    for (const k of keys) if (k in obj) out[k] = obj[k];
    return out;
  }

  function rememberStatic(full) {
    staticPart = pick(full, STATIC_TOP_KEYS);
    staticTokensByKey = {};
    for (const t of full.tokens ?? []) {
      staticTokensByKey[rowKey(t, -1)] = pick(t, STATIC_TOKEN_KEYS);
    }
  }

  function mergeLive(live) {
    // Old servers and hermetic mocks answer the live URL with the full shape:
    // refresh the static cache instead of rendering stale snapshots.
    if ("mode" in live && "model_count" in live) rememberStatic(live);
    return {
      ...staticPart,
      ...live,
      tokens: (live.tokens ?? []).map((lt, i) => ({
        ...(staticTokensByKey[rowKey(lt, lt.index ?? i)] ?? {}),
        ...lt,
      })),
    };
  }

  // Shared query store owns the poll loop, visibility gating, overlap guard,
  // and the full/live cadence (full on first poll, every 30 polls, every 5min,
  // on refresh). The static merge above stays page-local: full shapes refresh
  // the static cache in the data subscription below.
  let releaseQuery = null;
  let unsubData = null;
  let unsubError = null;
  const LIVE_QS = "?view=live";
  const overviewQuery = createQueryStore({
    intervalMs: 15000,
    fetchFull: (signal) => fetchAPI(adminApi.overview, { signal }),
    fetchLive: (signal) => fetchAPI(adminApi.overview + LIVE_QS, { signal }),
    merge: (_cached, live) => mergeLive(live),
  });
  const overviewStale = overviewQuery.stale;

  // R3 cold render: paint the last overview snapshot instantly with a stale
  // badge instead of a skeleton. Only full shapes seed (the merge needs the
  // static keys); the subscription below refreshes the static cache and
  // rewrites the cold cache on every confirmed pass.
  let seededAt = $state(0);
  {
    const cached = readColdCache("overview");
    const v = cached?.value;
    if (v && typeof v.mode === "string" && Array.isArray(v.tokens)) {
      if (overviewQuery.seed(v)) seededAt = cached.savedAt;
    }
  }
  onMount(() => {
    recordPageVisit("overview");
    fetchRecentErrors();
    releaseQuery = overviewQuery.ensure();
    unsubData = overviewQuery.data.subscribe((v) => {
      if (v) {
        // Old servers and hermetic mocks answer the live URL with the full
        // shape: refresh the static cache instead of rendering stale data.
        if ("mode" in v && "model_count" in v) rememberStatic(v);
        data = v;
        loading = false;
        error = "";
        // Refresh the cold-render cache for the next mount (warn-only,
        // size-capped; oversized snapshots simply skip the write).
        writeColdCache("overview", v);
      }
    });
    unsubError = overviewQuery.error.subscribe((e) => {
      if (e) {
        error = e;
        loading = false;
      }
    });
    function onConfigSaved() {
      staticPart = null;
      overviewQuery.refresh();
    }
    window.addEventListener("fp-config-saved", onConfigSaved);
    return () => {
      window.removeEventListener("fp-config-saved", onConfigSaved);
      unsubData?.();
      unsubError?.();
      releaseQuery?.();
    };
  });
  // Worst-account callout: single token needing attention — banned first,
  // then cooldown active, then lowest requests/day headroom.
  // Backend verdict: the gateway never emits a "quarantined" session_status
  // (statuses stay wire-faithful) — quarantine rides its own card fields,
  // so the predicate reads those plus ban_type, not the status string.
  function isBanned(t) {
    if (!t) return false;
    if (t.ban_type) return true;
    if (t.quarantined) return true;
    return t.session_status === "banned";
  }
  function dayHeadroom(t) {
    const limit = t.requests_per_day_limit ?? 0;
    if (!(limit > 0)) return Number.POSITIVE_INFINITY;
    return limit - (t.requests_per_day ?? 0);
  }
  let worstAccount = $derived.by(() => {
    const tokens = data?.tokens ?? [];
    if (tokens.length === 0) return null;
    let worst = tokens[0];
    for (let i = 1; i < tokens.length; i++) {
      const a = tokens[i];
      const b = worst;
      if (!!isBanned(a) !== !!isBanned(b)) {
        if (isBanned(a)) worst = a;
        continue;
      }
      if (!!a.cooldown_active !== !!b.cooldown_active) {
        if (a.cooldown_active) worst = a;
        continue;
      }
      if (dayHeadroom(a) < dayHeadroom(b)) worst = a;
    }
    if (isBanned(worst) || worst.cooldown_active) {
      return worst;
    }
    return null;
  });
  // At-risk account callout surfaces as a toast (error when banned, warning
  // for cooldown); the inline slot keeps only the Open Tokens link. One toast
  // per account+condition — the key guard stops the 15s poll from re-pushing
  // and holds across the 10s fade, and clearing the condition dismisses it.
  let cooldownToast = $state(0);
  let cooldownKey = $state("");
  $effect(() => {
    const w = worstAccount;
    const cond = isBanned(w)
      ? "banned"
      : isExhausted(w)
        ? "exhausted"
        : "cooldown";
    const key = w ? `${w.index}-${cond}` : "";
    if (key === cooldownKey) return;
    if (cooldownToast) {
      dismissToast(cooldownToast);
      cooldownToast = 0;
    }
    cooldownKey = key;
    if (w) {
      let title = $tr("Account #{index} needs attention", { index: w.index });
      let body = w.email || w.session_status || "";
      if (isExhausted(w)) {
        const resetAt = resetTimeFor(w);
        title = $tr("Account #{index} exhausted", { index: w.index });
        body = resetAt
          ? $tr("Daily Freebucks limit reached. Resets at {time}", {
              time: formatLocalDate(resetAt),
            })
          : $tr("Daily Freebucks limit reached");
      }
      cooldownToast = pushToast({
        tone: isBanned(w) ? "error" : "warning",
        title,
        body,
      });
    }
  });
  onDestroy(() => {
    if (cooldownToast) dismissToast(cooldownToast);
  });

  // Recent-errors mini-list: one-shot logs fetch per mount (no polling).
  // Failures hide the section silently.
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

  function retry() {
    error = "";
    loading = true;
    overviewQuery.refresh();
  }
  let poolTotal = $derived(data?.tokens?.length ?? 0);
  let busyTokens = $derived(
    data?.tokens?.filter((t) => t.active_runs > 0).length ?? 0,
  );
  let cooldownTokens = $derived(
    data?.tokens?.filter((t) => t.cooldown_active).length ?? 0,
  );
  let bannedTokens = $derived(
    data?.tokens?.filter((t) => isBanned(t)).length ?? 0,
  );
  let requestsToday = $derived(
    data?.tokens?.reduce((s, t) => s + (t.requests || 0), 0) ?? 0,
  );

  // Dynamic Base URL follows the browser's current host (VPS IP, domain, VPN reverse proxy)
  // as computed dynamically by the backend from the request headers (Host, X-Forwarded-Host/Proto).
  let dynamicBaseURL = $derived.by(() => {
    if (data?.base_url) {
      return data.base_url;
    }
    if (typeof window !== "undefined" && window.location.host) {
      return `${window.location.protocol}//${window.location.host}/v1`;
    }
    return "http://127.0.0.1:3457/v1";
  });
</script>

<PageShell
  crumb="freebuff-proxy / Admin / overview.conf"
  title={$tr("Overview")}
  description={$tr("Live proxy status and token pool telemetry")}
  {loading}
  {error}
  onRetry={retry}
>
  {#snippet actions()}
    {#if data}
      {#if $overviewStale}
        <StaleBadge savedAt={seededAt} />
      {/if}
      <StatusBadge status={data.mode} tone="info" />
      <span class="fp-num text-xs text-[var(--fp-dim)]">up {data.uptime}</span>
    {/if}
  {/snippet}

  <!-- Upstream announcements and broadcasts (folded inline) -->
  {#if loaded && notices.length > 0}
    <div
      class="mb-4 rounded border border-[var(--fp-border)] bg-[var(--fp-surface)] overflow-hidden"
      role="region"
      aria-label={$tr("Upstream Announcements")}
    >
      <!-- Header bar: stacks on mobile so the peak badge drops to its own line -->
      <div
        class="flex flex-col sm:flex-row sm:items-center sm:justify-between px-3.5 py-2.5 bg-[var(--fp-surface-2)]/60 border-b border-[var(--fp-border)]/50 gap-2"
      >
        <div class="flex items-center gap-2 min-w-0 w-full sm:w-auto sm:flex-1">
          <span
            class="flex items-center justify-center w-5 h-5 rounded-sm bg-[var(--fp-accent)]/15 text-[var(--fp-accent)] shrink-0"
          >
            <Megaphone size={13} />
          </span>
          <span
            class="text-xs font-semibold uppercase tracking-wider text-[var(--fp-muted)] min-w-0 truncate"
          >
            {$tr("Upstream Notices & Broadcasts")}
          </span>
          <span
            class="text-[10px] px-1.5 py-0.5 rounded-full font-mono font-medium bg-[var(--fp-accent)]/10 text-[var(--fp-accent)] shrink-0"
          >
            {notices.length}
          </span>
        </div>

        <div
          class="flex items-center gap-1 min-w-0 max-w-full w-full sm:w-auto sm:justify-end"
        >
          {#if peakHours}
            <div
              class="flex min-w-0 w-fit max-w-full items-center gap-1.5 px-2 py-0.5 rounded text-[11px] font-mono break-words {peakHours.is_peak
                ? 'bg-[var(--fp-warning)]/15 text-[var(--fp-warning)] border border-[var(--fp-warning)]/30'
                : 'bg-[var(--fp-accent)]/15 text-[var(--fp-accent)] border border-[var(--fp-accent)]/30'}"
              title={peakHours.is_peak
                ? $tr(
                    "Peak pricing ends {local} your time (Mon-Fri 00:00-10:00 UTC)",
                    { local: peakLocal() },
                  )
                : $tr(
                    "Next peak window starts {local} your time (Mon-Fri 00:00-10:00 UTC)",
                    { local: peakLocal() },
                  )}
            >
              <Clock size={11} class="shrink-0" />
              <span class="min-w-0">
                {peakHours.is_peak
                  ? $tr("Peak ends {local} ({in} left)", {
                      local: peakLocal(),
                      in: peakLeft,
                    })
                  : $tr("Peak starts {local} ({in})", {
                      local: peakLocal(),
                      in: peakLeft,
                    })}
              </span>
            </div>
          {/if}
          <button
            type="button"
            class="inline-flex items-center justify-center p-1 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface)] transition-colors shrink-0"
            onclick={() => (bannerCollapsed = !bannerCollapsed)}
            title={bannerCollapsed
              ? $tr("Expand announcements")
              : $tr("Collapse announcements")}
            aria-label={bannerCollapsed
              ? $tr("Expand announcements")
              : $tr("Collapse announcements")}
          >
            <ChevronDown
              size={14}
              class="transition-transform duration-150 {bannerCollapsed
                ? '-rotate-90'
                : ''}"
            />
          </button>
        </div>
      </div>

      {#if !bannerCollapsed}
        <!-- Notice items: X folds an item into the slim bar above; unfold
      restores it. Nothing is removed until reload. -->
        <div class="p-3 flex flex-col gap-2.5">
          {#each notices as notice (notice.id)}
            {#if folded.has(notice.id)}
              <div
                class="px-3 py-1.5 rounded border border-[var(--fp-border)] bg-[var(--fp-surface-2)]/50 text-xs flex items-center justify-between gap-2"
              >
                <span class="font-medium text-[var(--fp-muted)] truncate">
                  {notice.title}
                </span>
                <button
                  type="button"
                  class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] shrink-0"
                  onclick={() => toggleFold(notice.id)}
                  title={$tr("Show notice")}
                  aria-label={$tr("Show {title}", { title: notice.title })}
                >
                  <ChevronDown size={14} />
                </button>
              </div>
            {:else}
              <div
                class="p-3 rounded border text-xs flex flex-row items-start justify-between gap-2 sm:items-center sm:gap-3 {notice.tone ===
                'accent'
                  ? 'bg-[var(--fp-accent)]/10 border-[var(--fp-accent)]/25'
                  : notice.tone === 'warning'
                    ? 'bg-[var(--fp-warning)]/10 border-[var(--fp-warning)]/25'
                    : 'bg-[var(--fp-surface-2)]/70 border-[var(--fp-border)]'}"
              >
                <div class="flex items-start gap-2.5 min-w-0 flex-1">
                  <div class="shrink-0 mt-0.5">
                    {#if notice.type === "peak_hours"}
                      <Clock size={15} class="text-[var(--fp-warning)]" />
                    {:else if notice.type === "announcement"}
                      <Sparkles size={15} class="text-[var(--fp-accent)]" />
                    {:else}
                      <Megaphone size={15} class="text-[var(--fp-muted)]" />
                    {/if}
                  </div>

                  <div class="flex flex-col gap-0.5 min-w-0">
                    <div class="flex items-center gap-2 flex-wrap">
                      <span class="font-semibold text-[var(--fp-text)]">
                        {notice.title}
                      </span>
                      {#if notice.badge}
                        <span
                          class="text-[9px] uppercase tracking-wider font-semibold px-1.5 py-0.5 rounded font-mono {notice.tone ===
                          'accent'
                            ? 'bg-[var(--fp-accent)]/20 text-[var(--fp-accent)]'
                            : notice.tone === 'warning'
                              ? 'bg-[var(--fp-warning)]/20 text-[var(--fp-warning)]'
                              : 'bg-[var(--fp-surface)] text-[var(--fp-muted)]'}"
                        >
                          {notice.badge}
                        </span>
                      {/if}
                    </div>
                    <p
                      class="text-[var(--fp-muted)] leading-relaxed break-words pr-2"
                    >
                      {notice.message}
                    </p>
                  </div>
                </div>

                <div
                  class="flex items-center gap-1.5 shrink-0 self-start sm:self-center"
                >
                  {#if notice.url}
                    <a
                      href={notice.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="fp-btn fp-btn-ghost fp-btn-sm inline-flex items-center gap-1 text-[var(--fp-accent)] hover:underline"
                    >
                      <span>{$tr("Learn More")}</span>
                      <ExternalLink size={11} />
                    </a>
                  {/if}
                  <button
                    type="button"
                    class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)]"
                    onclick={() => toggleFold(notice.id)}
                    title={$tr("Fold notice")}
                    aria-label={$tr("Fold {title}", { title: notice.title })}
                  >
                    <X size={14} />
                  </button>
                </div>
              </div>
            {/if}
          {/each}
        </div>
      {/if}
    </div>
  {/if}

  {#if data}
    {#if data.has_tokens}
      <!-- KPI row (pooled tokens active) -->
      <KpiGrid
        items={[
          {
            label: $tr("Fleet accounts"),
            value: poolTotal,
            hint: $tr("upstream accounts in pool"),
          },
          {
            label: $tr("Busy"),
            value: busyTokens,
            hint: $tr("accounts with active leases"),
            tone: busyTokens > 0 ? "good" : "default",
          },
          {
            label: $tr("Cooldown"),
            value: cooldownTokens,
            hint: cooldownTokens > 0 ? $tr("temporarily cooling") : undefined,
            tone: cooldownTokens > 0 ? "warn" : "default",
          },
          {
            label: $tr("Banned"),
            value: bannedTokens,
            hint: $tr("banned by upstream"),
            tone: bannedTokens > 0 ? "bad" : "default",
          },
          {
            label: $tr("Requests today"),
            value: requestsToday,
            hint: $tr("served today"),
          },
          {
            label: $tr("Models"),
            value: data.model_count ?? 0,
            hint: $tr("served models"),
          },
        ]}
      />
      {#if worstAccount}
        {@const w = worstAccount}
        <div
          class="flex items-center justify-between gap-3 px-3 py-2 rounded-[3px] border border-[var(--fp-warning)]/30 bg-[var(--fp-warning)]/10 text-xs"
        >
          <div class="flex items-center gap-2 min-w-0">
            <span class="led led-warn shrink-0" aria-hidden="true"></span>
            <span class="text-[var(--fp-text)]">
              {#if isExhausted(w)}
                {@const resetAt = resetTimeFor(w)}
                {$tr("Account #{index} exhausted", { index: w.index + 1 })}
                {#if resetAt}
                  <span class="fp-num text-[var(--fp-warning)] font-medium">
                    · {$tr("resets at {time}", {
                      time: formatLocalDate(resetAt),
                    })}</span
                  >
                {/if}
              {:else}
                {$tr("Account #{index} needs attention", {
                  index: w.index + 1,
                })}
              {/if}
            </span>
          </div>
          <a
            href="#tokens"
            class="text-[var(--fp-warning)] hover:underline shrink-0 font-medium"
          >
            {$tr("Open Accounts")} →
          </a>
        </div>
      {/if}
    {:else}
      <!-- Empty pool summary -->
      <KpiGrid
        items={[
          {
            label: $tr("Fleet accounts"),
            value: 0,
            hint: $tr("upstream accounts in pool"),
          },
          {
            label: $tr("Served Models"),
            value: data.model_count ?? 0,
            hint: $tr("OpenAI & Anthropic"),
          },
        ]}
      />

      <Card
        title={$tr("Gateway Ready — Pooled Relay")}
        description={$tr(
          "The gateway is online and ready for traffic. Add FreeBuff accounts to create a shared token pool.",
        )}
      >
        {#snippet actions()}
          <a
            href="#tokens"
            class="fp-btn fp-btn-secondary fp-btn-sm inline-flex items-center gap-1.5"
          >
            <span>{$tr("Manage Accounts")}</span>
          </a>
        {/snippet}
        <div class="text-xs text-[var(--fp-muted)] space-y-2">
          <p>
            <strong class="text-[var(--fp-text)]"
              >{$tr("Pooled Mode (Ready):")}</strong
            >
            {$tr(
              "Add FreeBuff accounts in Accounts (via Device Login or pasting tokens) to enable shared pool rotation, admission coercion, and Client API Key routing.",
            )}
          </p>
        </div>
      </Card>
    {/if}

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
              "Authentication: Use any Client API Key below via Bearer token or x-api-key header.",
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
                  class="px-1.5 py-0.5 rounded bg-[var(--fp-surface)] border border-[var(--fp-border)] font-mono text-[10px] text-[#A78BFA]"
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
