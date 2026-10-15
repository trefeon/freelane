<script>
  import { onMount } from "svelte";
  import Card from "./Card.svelte";
  import Button from "./Button.svelte";
  import EmptyState from "./EmptyState.svelte";
  import CopyButton from "./CopyButton.svelte";
  import { fetchAPI } from "../api/client.js";
  import { adminApi } from "../api/paths.js";
  import { tr } from "../i18n.js";

  /**
   * ModelsPanel — the served lane catalog (lane era, S4).
   *
   * Data: GET /admin/api/lanes — one row per lane with the models
   * MODELS_ALLOW currently serves, exactly the /v1/models surface in admin
   * form (server/laneCatalogForDashboard). The panel flattens it into a
   * model list; the Overview lane summary renders the per-lane view.
   *
   * A lane with zero served models stays in the payload (the allowlist
   * gates them); when every lane is empty the panel says so instead of
   * rendering a bare table.
   *
   * @prop {number} [cursor=0] — shared "Refresh all" cursor (Activity);
   *   a new value refetches.
   */
  let { cursor = 0 } = $props();

  let data = $state(null);
  let loading = $state(true);
  let error = $state("");

  async function load() {
    loading = true;
    try {
      data = await fetchAPI(adminApi.lanes);
      error = "";
    } catch (e) {
      error = e.message || $tr("Failed to load models");
    } finally {
      loading = false;
    }
  }

  onMount(load);
  // Shared "Refresh all" cursor: refetch only on advance (a mount-time 0 is
  // the initial value, so the effect does not double-fetch on mount).
  let lastCursor = cursor;
  $effect(() => {
    if (cursor !== lastCursor) {
      lastCursor = cursor;
      load();
    }
  });

  // Flat model rows, lane order preserved (registry order → declaration
  // order), each carrying its lane's identity for the Lane column.
  let rows = $derived.by(() => {
    const out = [];
    for (const lane of data?.lanes ?? []) {
      for (const m of lane.models ?? []) {
        out.push({ ...m, lane: lane.id, direct_only: lane.direct_only });
      }
    }
    return out;
  });
  let laneCount = $derived((data?.lanes ?? []).length);

  // 128000 -> "128k", 1000000 -> "1M"; non-positive reads as "—".
  function compact(n) {
    const v = Number(n);
    if (!Number.isFinite(v) || v <= 0) return "—";
    if (v >= 1e6) return `${(v / 1e6).toFixed(v % 1e6 ? 1 : 0)}M`;
    if (v >= 1000) return `${(v / 1000).toFixed(v % 1000 ? 1 : 0)}k`;
    return String(v);
  }
  function caps(m) {
    const out = [];
    if (m.supports_tools)
      out.push({ label: "tools", title: $tr("Tool calls") });
    if (m.supports_streaming)
      out.push({ label: "stream", title: $tr("Real SSE streaming") });
    if (m.supports_reasoning)
      out.push({
        label: "reasoning",
        title: m.reasoning_efforts?.length
          ? $tr("Reasoning efforts: {list}", {
              list: m.reasoning_efforts.join("/"),
            })
          : $tr("Reasoning deltas observed"),
      });
    if (m.supports_vision)
      out.push({ label: "vision", title: $tr("Image input") });
    return out;
  }
</script>

{#if loading && !data}
  <div class="space-y-3" role="status" aria-label={$tr("Loading models")}>
    <div class="skeleton skeleton-card h-16"></div>
    <div class="skeleton skeleton-card h-64"></div>
  </div>
{:else if error && !data}
  <div class="flex flex-col gap-3">
    <p class="text-sm text-[var(--fp-error)]" data-testid="inline-error">
      {error}
    </p>
    <div>
      <Button variant="secondary" onclick={load}>{$tr("Retry")}</Button>
    </div>
  </div>
{:else if data && laneCount === 0}
  <EmptyState
    title={$tr("No lanes registered")}
    description={$tr(
      "The gateway has no keyless lane table, so no model can be served. A boot with a malformed built-in lane aborts instead, so this is the empty-table state.",
    )}
  />
{:else if data && rows.length === 0}
  <EmptyState
    title={$tr("No served models")}
    description={$tr(
      "MODELS_ALLOW currently gates every model the registered lanes declare. Clear or widen the allowlist in Settings to serve them again.",
    )}
  />
{:else if data}
  <p class="text-xs text-[var(--fp-muted)]" data-testid="models-note">
    {$tr("{count} models served across {lanes} lanes", {
      count: rows.length,
      lanes: laneCount,
    })}
    — {$tr(
      "measured spec locks; the ids below are exactly what /v1/models answers.",
    )}
  </p>

  <Card title={$tr("Model catalog")} pad="none">
    <!-- Desktop: table (lg+), same geometry contract as every table here —
         fixed layout, every variable cell truncates inside itself, no
         horizontal scrollbar. Below lg the stacked cards take over. -->
    <div class="hidden lg:block overflow-x-auto">
      <table class="fp-table w-full table-fixed">
        <caption class="sr-only"
          >{$tr(
            "Served models — id, lane, context, output cap, capabilities and wire shapes",
          )}</caption
        >
        <thead>
          <tr>
            <th scope="col" class="w-full">{$tr("Model")}</th>
            <th scope="col" class="w-[1%] whitespace-nowrap"
              >{$tr("Context")}</th
            >
            <th scope="col" class="w-[1%] whitespace-nowrap"
              >{$tr("Max out")}</th
            >
            <th scope="col" class="w-[1%] whitespace-nowrap">{$tr("Shapes")}</th
            >
            <th scope="col" class="w-[1%] whitespace-nowrap"
              >{$tr("Capabilities")}</th
            >
          </tr>
        </thead>
        <tbody>
          {#each rows as m (m.id)}
            {@const cs = caps(m)}
            <tr>
              <td class="w-full min-w-0">
                <div class="flex flex-col gap-0.5 min-w-0">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <strong
                      class="fp-mono text-xs font-semibold text-[var(--fp-text)] truncate"
                      title={m.id}>{m.id}</strong
                    >
                    <CopyButton
                      text={m.id}
                      label={$tr("Copy model ID")}
                      iconOnly
                    />
                  </div>
                  <div
                    class="flex items-center gap-1.5 flex-wrap text-[11px] text-[var(--fp-dim)] min-w-0"
                  >
                    <span
                      class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] font-mono uppercase tracking-wider"
                      >{m.lane}</span
                    >
                    {#if m.alias}
                      <span
                        class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-accent)]/30 bg-[var(--fp-accent-dim)] font-mono text-[var(--fp-accent)]"
                        title={$tr("Short alias")}>{m.alias}</span
                      >
                    {/if}
                    <code
                      class="fp-num truncate max-w-[220px] text-[var(--fp-muted)]"
                      title={$tr("Wire id on the lane: {id}", {
                        id: m.upstream_id,
                      })}>↳ {m.upstream_id}</code
                    >
                    {#if m.reasoning_efforts?.length}
                      <span
                        >· {$tr("think")} {m.reasoning_efforts.join("/")}</span
                      >
                    {/if}
                  </div>
                </div>
              </td>
              <td
                class="w-[1%] whitespace-nowrap fp-num text-xs"
                title={$tr("{n} tokens", { n: String(m.context_tokens) })}
                >{compact(m.context_tokens)}</td
              >
              <td
                class="w-[1%] whitespace-nowrap fp-num text-xs"
                title={$tr("{n} tokens", { n: String(m.max_output_tokens) })}
                >{compact(m.max_output_tokens)}</td
              >
              <td class="w-[1%] whitespace-nowrap">
                <span class="inline-flex flex-wrap gap-1">
                  {#each m.wire_shapes ?? [] as shape (shape)}
                    <span
                      class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] text-[10px] font-mono uppercase tracking-wider text-[var(--fp-muted)]"
                      >{shape}</span
                    >
                  {/each}
                </span>
              </td>
              <td class="w-[1%]">
                <span class="inline-flex flex-wrap gap-1">
                  {#each cs as cap (cap.label)}
                    <span
                      class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] text-[10px] font-mono uppercase tracking-wider text-[var(--fp-muted)]"
                      title={cap.title}>{cap.label}</span
                    >
                  {/each}
                  {#if cs.length === 0}
                    <span class="text-[var(--fp-dim)]">—</span>
                  {/if}
                </span>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>

    <!-- Stacked cards (< lg): same rows, same facts, taller composition. -->
    <ul class="lg:hidden divide-y divide-[var(--fp-border)]">
      {#each rows as m (m.id)}
        {@const cs = caps(m)}
        <li class="p-4 flex flex-col gap-2">
          <div class="flex items-start justify-between gap-2 min-w-0">
            <div class="flex items-center gap-1.5 min-w-0">
              <strong
                class="fp-mono text-xs font-semibold text-[var(--fp-text)] truncate"
                title={m.id}>{m.id}</strong
              >
              <CopyButton text={m.id} label={$tr("Copy model ID")} iconOnly />
            </div>
          </div>
          <div class="flex items-center gap-1.5 flex-wrap text-[11px]">
            <span
              class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] font-mono uppercase tracking-wider text-[var(--fp-dim)]"
              >{m.lane}</span
            >
            {#if m.alias}
              <span
                class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-accent)]/30 bg-[var(--fp-accent-dim)] font-mono text-[var(--fp-accent)]"
                >{m.alias}</span
              >
            {/if}
            {#each m.wire_shapes ?? [] as shape (shape)}
              <span
                class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] text-[10px] font-mono uppercase tracking-wider text-[var(--fp-muted)]"
                >{shape}</span
              >
            {/each}
          </div>
          <div
            class="flex flex-wrap gap-x-4 gap-y-1 fp-num text-[11px] text-[var(--fp-muted)]"
          >
            <span
              >{$tr("Context")}
              <span class="text-[var(--fp-text)]"
                >{compact(m.context_tokens)}</span
              ></span
            >
            <span
              >{$tr("Max out")}
              <span class="text-[var(--fp-text)]"
                >{compact(m.max_output_tokens)}</span
              ></span
            >
            {#if m.reasoning_efforts?.length}
              <span
                >{$tr("think")}
                <span class="text-[var(--fp-text)]"
                  >{m.reasoning_efforts.join("/")}</span
                ></span
              >
            {/if}
          </div>
          <div class="flex flex-wrap gap-1">
            {#each cs as cap (cap.label)}
              <span
                class="px-1.5 py-px rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] text-[10px] font-mono uppercase tracking-wider text-[var(--fp-muted)]"
                title={cap.title}>{cap.label}</span
              >
            {/each}
          </div>
          <code
            class="fp-num text-[10px] text-[var(--fp-dim)] truncate"
            title={m.upstream_id}>↳ {m.upstream_id}</code
          >
        </li>
      {/each}
    </ul>
  </Card>
{/if}
