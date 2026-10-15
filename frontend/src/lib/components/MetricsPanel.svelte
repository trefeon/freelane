<script>
  import { RefreshCw } from "@lucide/svelte";
  import Card from "./Card.svelte";
  import Stat from "./Stat.svelte";
  import { notifyOnce, clearNotify } from "../stores/toast.js";
  import Button from "./Button.svelte";
  import SegmentedControl from "./SegmentedControl.svelte";
  import { fetchAPI } from "../api/client.js";
  import { adminApi } from "../api/paths.js";
  import { formatTime } from "../utils/format.js";
  import { tr } from "../i18n.js";

  /**
   * MetricsPanel — the token-usage view (lane era, S4).
   *
   * Data: GET /admin/api/usage?range=… (range totals + per-entry detail;
   * the in-memory ring resets on restart by design). The pooled-era metrics
   * endpoint (retries, fingerprint rotations, per-account distribution)
   * died with the pool in the Freebuff removal — nothing here reads it.
   *
   * @prop {number} [cursor=0] — shared "Refresh all" cursor (Activity)
   * @prop {(text?: string) => void} [onOpenLogs] — log cross-link
   */
  let { cursor = 0, onOpenLogs = null } = $props();

  // Usage overview: range tabs + overview/details toggle.
  let usageRange = $state("today");
  let usageView = $state("overview");
  let usage = $state(null);
  let usageLoading = $state(true);
  let usageError = $state("");
  // R5 discipline: one toast per distinct message under the usage key.
  function notifyUsageError(msg) {
    if (!msg) {
      clearNotify("metrics-usage");
      return;
    }
    notifyOnce("metrics-usage", { tone: "error", title: msg });
  }

  async function fetchUsage(range) {
    usageLoading = true;
    try {
      usage = await fetchAPI(
        `${adminApi.usage}?range=${encodeURIComponent(range)}`,
      );
      usageError = "";
      notifyUsageError("");
    } catch (e) {
      usageError = e.message || $tr("Failed to load usage");
      notifyUsageError(usageError);
    } finally {
      usageLoading = false;
    }
  }

  // Usage refetch: runs on mount, on range change, and on Refresh-all.
  // Both reads are in the effect body so they stay tracked; fetchUsage
  // takes the range as a parameter and reads no reactive state itself.
  $effect(() => {
    const range = usageRange;
    if (cursor >= 0) fetchUsage(range);
  });
</script>

<div class="space-y-6">
  <!-- Token usage overview: range tabs, overview/details toggle, four
       total cards, per-entry table in details mode. -->
  <Card
    title={$tr("Token usage")}
    description={$tr(
      "LLM prompt and completion tokens across all model requests. History is in-memory and resets on restart.",
    )}
    pad="none"
  >
    {#snippet actions()}
      <div
        class="flex min-w-0 max-w-full flex-wrap items-center gap-2 [&>*]:min-w-0 [&>*]:shrink"
      >
        <SegmentedControl
          bind:value={usageRange}
          options={[
            { id: "today", label: "Today" },
            { id: "24h", label: "24h" },
            { id: "7d", label: "7D" },
            { id: "30d", label: "30D" },
            { id: "60d", label: "60D" },
          ]}
          ariaLabel={$tr("Usage range")}
          size="xs"
        />
        <SegmentedControl
          bind:value={usageView}
          options={[
            { id: "overview", label: $tr("Overview") },
            { id: "details", label: $tr("Details") },
          ]}
          ariaLabel={$tr("Usage view")}
          size="xs"
        />
      </div>
    {/snippet}
    <div class="px-5 py-4">
      {#if usageLoading && !usage}
        <div
          class="grid grid-cols-2 sm:grid-cols-4 gap-4"
          role="status"
          aria-label={$tr("Loading usage")}
          aria-busy="true"
        >
          {#each Array(4) as _, i (i)}
            <div class="skeleton skeleton-card h-24"></div>
          {/each}
        </div>
        <span class="sr-only">{$tr("Loading usage")}</span>
      {:else if usageError && !usage}
        <div class="space-y-3">
          <p class="text-sm text-[var(--fp-error)]" data-testid="inline-error">
            {usageError}
          </p>
          <Button variant="secondary" onclick={() => fetchUsage(usageRange)}>
            <RefreshCw size={15} />
            {$tr("Retry")}
          </Button>
        </div>
      {:else}
        {@const totals = usage?.totals ?? {}}
        <div class="grid grid-cols-2 sm:grid-cols-4 gap-4">
          <Card class="p-4">
            <Stat
              label={$tr("Total requests")}
              value={Number(totals.requests ?? 0).toLocaleString()}
              hint={$tr("in selected window")}
            />
          </Card>
          <Card class="p-4">
            <Stat
              label={$tr("Input tokens")}
              value={Number(totals.input ?? 0).toLocaleString()}
              hint={$tr("prompts processed")}
            />
          </Card>
          <Card class="p-4">
            <Stat
              label={$tr("Cached tokens")}
              value={Number(totals.cached ?? 0).toLocaleString()}
              hint={$tr("prompt cache hits")}
              tone={Number(totals.cached ?? 0) > 0 ? "good" : "default"}
            />
          </Card>
          <Card class="p-4">
            <Stat
              label={$tr("Output tokens")}
              value={Number(totals.output ?? 0).toLocaleString()}
              hint={$tr("model completions")}
            />
          </Card>
        </div>
        {#if usageView === "details"}
          {#if usage?.entries?.length}
            <!-- Per-request table. Same contract as every table here: it
              never scrolls. Wide containers (≥ 750px) show the six data
              columns; a narrower container collapses the four counters into a
              two-line composition inside one cell (`in … · cached …` /
              `out … · total …`) instead of widening the table. The time
              column keeps a compact HH:MM:SS with the full stamp in `title`
              so the widest column cannot push the table past its budget. -->
            <div class="overflow-x-auto mt-4 @container">
              <table class="fp-table w-full">
                <caption class="sr-only"
                  >{$tr(
                    "Per-request token usage — time, model and token counts",
                  )}</caption
                >
                <thead>
                  <tr>
                    <th scope="col" class="w-[1%] whitespace-nowrap"
                      >{$tr("Time")}</th
                    >
                    <th scope="col" class="w-full">{$tr("Model")}</th>
                    <th scope="col" class="num w-[1%] @max-[749px]:hidden"
                      >{$tr("Input")}</th
                    >
                    <th scope="col" class="num w-[1%] @max-[749px]:hidden"
                      >{$tr("Cached")}</th
                    >
                    <th scope="col" class="num w-[1%] @max-[749px]:hidden"
                      >{$tr("Output")}</th
                    >
                    <th scope="col" class="num w-[1%] @max-[749px]:hidden"
                      >{$tr("Total")}</th
                    >
                    <th
                      scope="col"
                      class="num w-[1%] whitespace-nowrap @min-[750px]:hidden"
                      >{$tr("Tokens")}</th
                    >
                  </tr>
                </thead>
                <tbody>
                  {#each usage.entries as e (e.req_id ?? e.ts_ms)}
                    {@const tsMs = Number(e.ts_ms ?? 0)}
                    <tr>
                      <td
                        class="font-mono text-xs whitespace-nowrap w-[1%]"
                        title={new Date(tsMs).toLocaleString()}
                        >{formatTime(tsMs)}</td
                      >
                      <td class="font-mono text-xs w-full min-w-0"
                        ><span
                          class="block truncate max-w-[200px] @max-[749px]:max-w-none @max-[749px]:break-all @max-[749px]:whitespace-normal"
                          title={e.model}>{e.model ?? "—"}</span
                        ></td
                      >
                      <td class="num @max-[749px]:hidden"
                        >{Number(e.input ?? 0).toLocaleString()}</td
                      >
                      <td class="num @max-[749px]:hidden"
                        >{Number(e.cached ?? 0).toLocaleString()}</td
                      >
                      <td class="num @max-[749px]:hidden"
                        >{Number(e.output ?? 0).toLocaleString()}</td
                      >
                      <td class="num @max-[749px]:hidden"
                        >{Number(e.total ?? 0).toLocaleString()}</td
                      >
                      <td class="num @min-[750px]:hidden">
                        <span
                          class="block whitespace-normal text-right text-[11px] text-[var(--fp-muted)]"
                        >
                          <span class="text-[var(--fp-dim)]">{$tr("in")}</span>
                          {Number(e.input ?? 0).toLocaleString()} ·
                          <span class="text-[var(--fp-dim)]"
                            >{$tr("cached")}</span
                          >
                          {Number(e.cached ?? 0).toLocaleString()}
                        </span>
                        <span
                          class="block whitespace-normal text-right text-[11px] text-[var(--fp-muted)]"
                        >
                          <span class="text-[var(--fp-dim)]">{$tr("out")}</span>
                          {Number(e.output ?? 0).toLocaleString()} ·
                          <span class="text-[var(--fp-dim)]"
                            >{$tr("total")}</span
                          >
                          {Number(e.total ?? 0).toLocaleString()}
                        </span>
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {:else}
            <p class="mt-4 text-sm text-[var(--fp-muted)]">
              {$tr("No usage in this range yet.")}
              {$tr(
                "Entries appear after the next served request — widen the range or check Live for the realtime stream.",
              )}
              {#if onOpenLogs}
                <button
                  type="button"
                  onclick={() => onOpenLogs("")}
                  class="ml-1 text-[var(--fp-accent)] hover:underline cursor-pointer bg-transparent border-0 p-0"
                  >{$tr("Open Live →")}</button
                >
              {/if}
            </p>
          {/if}
        {/if}
      {/if}
    </div>
  </Card>
</div>
