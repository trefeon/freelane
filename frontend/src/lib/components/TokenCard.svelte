<script>
  import {
    ChevronUp,
    ChevronDown,
    ChevronDown as ChevronExpand,
    ChevronRight,
    Flame,
    Globe,
    LogOut,
    Unlock,
    Lock,
    Trash2,
  } from "@lucide/svelte";
  import Button from "./Button.svelte";
  import StatusBadge from "./StatusBadge.svelte";
  import TokenDetailsDrawer from "./TokenDetailsDrawer.svelte";
  import {
    statusFor,
    streakBadgeFor,
    sessionCountdownLabel,
    isExhausted,
    resetTimeFor,
    cooldownLabel,
  } from "../utils/tokenStatus.js";
  import { countryBadgeFor } from "../utils/country.js";
  import { formatLocalDate } from "../utils/format.js";
  import { tr } from "../i18n.js";

  /**
   * TokenCard — responsive row/card of one pooled token (folded from
   * TokenCardMobile): layout="row" renders the desktop (<tr>) table row,
   * layout="card" the stacked mobile card. The expanded drawer is shared
   * via TokenDetailsDrawer in both.
   *
   * @prop {object} token
   * @prop {number} idx
   * @prop {number} [totalTokens=1]
   * @prop {boolean} expanded
   * @prop {string} [spawnModel] — bindable
   * @prop {boolean} [actionPending]
   * @prop {boolean} [devToolsEnabled=false]
   * @prop {number|null} [now=null] — card-layout cooldown clock (falls back to the 1s tick)
   * @prop {"row"|"card"} [layout="row"]
   * @prop {() => void} onToggle
   * @prop {(action: string) => void} onAction
   * @prop {(model: string) => void} onSpawn
   * @prop {(action: string) => void} onRefresh
   * @prop {() => void} [onDropSession]
   * @prop {(from: number, to: number) => void} [onSwap]
   */
  let {
    token,
    idx,
    totalTokens = 1,
    expanded,
    spawnModel = $bindable(""),
    actionPending,
    devToolsEnabled = false,
    now = null,
    layout = "row",
    onToggle,
    onAction,
    onSpawn,
    onRefresh,
    onDropSession,
    onSwap,
    dragging = false,
    dragOver = false,
    onDragStart,
    onDragOver,
    onDragLeave,
    onDrop,
    onDragEnd,
  } = $props();

  const streak = $derived(streakBadgeFor(token));

  // Live session countdown (freebuff TUI parity). Anchor to the server's
  // ABSOLUTE expiry when the snapshot carries one (issue: a relative
  // `now + remaining_seconds` re-anchors on every poll and freezes the
  // timer at the admission value); fall back to the relative form for
  // older backends.
  let nowTick = $state(Date.now());
  $effect(() => {
    const t = setInterval(() => {
      nowTick = Date.now();
    }, 1000);
    return () => clearInterval(t);
  });
  const sessionEndsAtMs = $derived(
    token.session_expires_at
      ? new Date(token.session_expires_at).getTime()
      : Date.now() + (token.session_remaining_seconds || 0) * 1000,
  );
  const sessionRemaining = $derived(
    Math.max(0, Math.floor((sessionEndsAtMs - nowTick) / 1000)),
  );
  // Card layout reuses the parent clock when provided (identical 1s tick).
  const cardNow = $derived(now ?? nowTick);

  const st = $derived(statusFor(token));
  const countryBadge = $derived(countryBadgeFor(token));
</script>

{#if layout === "card"}
  <div
    draggable={totalTokens > 1 && !actionPending}
    ondragstart={(e) => onDragStart?.(e, idx)}
    ondragover={(e) => onDragOver?.(e, idx)}
    ondragleave={(e) => onDragLeave?.(e, idx)}
    ondrop={(e) => onDrop?.(e, idx)}
    ondragend={onDragEnd}
    title={totalTokens > 1
      ? $tr("Drag to reorder account position")
      : undefined}
    aria-label={totalTokens > 1
      ? $tr("Draggable account card {index}", { index: idx + 1 })
      : undefined}
    class="fp-inset rounded p-3.5 flex flex-col gap-2.5 transition-all {totalTokens >
      1 && !actionPending
      ? 'cursor-grab active:cursor-grabbing'
      : ''} {dragging
      ? 'opacity-30 bg-[var(--fp-surface-2)]/60'
      : dragOver
        ? 'border-[var(--fp-accent)] ring-2 ring-[var(--fp-accent)] bg-[var(--fp-accent)]/5'
        : ''}"
  >
    <!-- Header: identity + status share one wrap row; the email is capped
       tight (120px) so a long address never stretches the card. -->
    <div class="flex items-center justify-between gap-2">
      <div class="min-w-0 flex-1 flex flex-col gap-0.5">
        <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 min-w-0">
          <span class="fp-num text-xs font-semibold text-[var(--fp-text)]"
            >Account #{idx + 1}</span
          >
          <StatusBadge status={st.label} tone={st.tone} pulse={st.pulse} />
          {#if token.session_status === "active" && sessionRemaining > 0}
            <span
              class="fp-num text-[11px] text-[var(--fp-accent)] whitespace-nowrap"
              aria-label={`Session time remaining: ${sessionCountdownLabel(sessionRemaining)}`}
            >
              {sessionCountdownLabel(sessionRemaining)}
            </span>
          {/if}
          <span
            class="inline-flex items-center gap-1 text-[11px] whitespace-nowrap shrink-0 {streak.active
              ? 'text-[var(--fp-accent)]'
              : 'text-[var(--fp-dim)]'}"
            aria-label={streak.aria}
          >
            <Flame size={11} aria-hidden="true" />
            {streak.label}
          </span>
          {#if countryBadge}
            <span
              class="inline-flex items-center gap-1 text-[11px] whitespace-nowrap shrink-0 {countryBadge.tone ===
              'good'
                ? 'text-[var(--fp-accent)]'
                : 'text-[var(--fp-warning)]'}"
              aria-label={countryBadge.aria}
              data-testid="country-badge-{idx}"
            >
              <Globe size={11} aria-hidden="true" />
              {countryBadge.label}
            </span>
          {/if}
        </div>
        {#if token.email || token.account_id}
          <span
            class="text-[11px] text-[var(--fp-muted)] truncate max-w-[120px]"
            title={token.email || token.account_id}
          >
            {token.email || token.account_id}
          </span>
        {/if}
        {#if token.pinned_model}
          <span
            class="inline-flex items-center gap-1 text-[11px] text-[var(--fp-accent)] truncate max-w-[180px]"
            title={token.pinned_model}
          >
            <Lock size={11} aria-hidden="true" class="shrink-0" />
            <span class="truncate">{token.pinned_model}</span>
          </span>
        {/if}
      </div>
      <div class="flex items-center gap-1 shrink-0">
        {#if totalTokens > 1}
          <button
            type="button"
            disabled={actionPending || idx === 0}
            title={$tr("Move Up / Prioritize")}
            aria-label={$tr("Move Up")}
            onclick={() => onSwap?.(idx, idx - 1)}
            class="inline-flex items-center justify-center w-10 h-10 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface)] disabled:opacity-20 disabled:cursor-not-allowed transition-colors"
          >
            <ChevronUp size={16} />
          </button>
          <button
            type="button"
            disabled={actionPending || idx >= totalTokens - 1}
            title={$tr("Move Down")}
            aria-label={$tr("Move Down")}
            onclick={() => onSwap?.(idx, idx + 1)}
            class="inline-flex items-center justify-center w-10 h-10 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface)] disabled:opacity-20 disabled:cursor-not-allowed transition-colors"
          >
            <ChevronDown size={16} />
          </button>
        {/if}
      </div>
    </div>

    <!-- Usage stats: cooldown banner, then msgs / runs+reqs in one grid.
       Freebucks live on the Plans page. -->
    <div class="flex flex-col gap-2">
      {#if isExhausted(token)}
        {@const cd = cooldownLabel(token, cardNow)}
        {@const resetAt = resetTimeFor(token)}
        <div
          class="fp-inset px-2.5 py-1.5 text-xs text-[var(--fp-warning)] flex flex-wrap items-center justify-between gap-1"
        >
          <span class="font-medium">{$tr("Exhausted")}</span>
          <span class="fp-num text-[var(--fp-muted)]">
            {$tr("resets in {time}", { time: cd })}
            {#if resetAt}
              · {formatLocalDate(resetAt)}
            {/if}
          </span>
        </div>
      {:else if token.cooldown_active}
        {@const cd = cooldownLabel(token, cardNow)}
        <div class="fp-inset px-2.5 py-1.5 text-xs text-[var(--fp-warning)]">
          {$tr("Cooldown")} —
          <span class="fp-num">{cd}</span>
          {#if cd !== "expiring" && cd !== "—"}{$tr("remaining")}{/if}
        </div>
      {/if}
      <div class="fp-inset px-2.5 py-2 text-xs">
        <div class="grid grid-cols-2 gap-2">
          <div class="min-w-0 text-[var(--fp-muted)]">
            <span class="fp-num text-[var(--fp-text)]"
              >{token.messages_24h}</span
            >
            {$tr("msgs 24h")}
          </div>
          <div class="min-w-0 text-[var(--fp-dim)]">
            <span
              >runs <span class="fp-num text-[var(--fp-text)]"
                >{token.active_runs}</span
              ></span
            >
            <span class="ml-2">
              reqs <span class="fp-num text-[var(--fp-text)]"
                >{token.requests}</span
              >
            </span>
          </div>
        </div>
      </div>
    </div>

    <!-- Footer: expand chevron left, actions right -->
    <div
      class="flex items-center justify-between gap-2 pt-0.5 border-t border-[var(--fp-border)]"
    >
      <button
        type="button"
        onclick={onToggle}
        aria-expanded={expanded}
        aria-label={expanded
          ? `Collapse details for account ${idx + 1}`
          : `Expand details for account ${idx + 1}`}
        class="inline-flex items-center justify-center w-11 h-11 shrink-0 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface)] transition-colors"
      >
        {#if expanded}
          <ChevronExpand size={17} class="rotate-180" />
        {:else}
          <ChevronDown size={17} class="rotate-[-90deg]" />
        {/if}
      </button>
      <div
        class="flex items-center gap-1.5 flex-wrap justify-end [&_.fp-btn]:min-h-[44px]"
      >
        {#if token.cooldown_active}
          <Button
            variant="ghost"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("clear")}
          >
            <Unlock size={13} />
            <span>{$tr("Clear")}</span>
          </Button>
        {/if}
        {#if token.locked}
          <Button
            variant="secondary"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("unlock")}
          >
            <Unlock size={13} />
            <span>{$tr("Unlock")}</span>
          </Button>
        {:else}
          <Button
            variant="ghost"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("lock")}
          >
            <Lock size={13} />
            <span>{$tr("Lock")}</span>
          </Button>
        {/if}
        {#if token.session_status === "active" && token.session_instance && token.session_remaining_seconds > 0 && token.session_model}
          <Button
            variant="secondary"
            size="sm"
            disabled={actionPending}
            onclick={() => onDropSession?.()}
          >
            <span>{$tr("Drop Session")}</span>
          </Button>
        {/if}
        <Button
          variant="danger"
          size="sm"
          disabled={actionPending}
          onclick={() => onAction("remove")}
        >
          <Trash2 size={13} />
          <span>{$tr("Remove")}</span>
        </Button>
      </div>
    </div>
    <!-- Details (secondary info + drawer) behind the expand chevron -->
    {#if expanded}
      <div class="flex flex-col gap-2">
        <div class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-xs">
          <span class="text-[var(--fp-muted)]">{$tr("Instance")}</span>
          <span class="min-w-0 flex flex-col items-start gap-1">
            {#if token.session_instance}
              <code class="fp-num break-all select-all"
                >{token.session_instance}</code
              >
            {:else if !token.session_model}
              <span class="text-[var(--fp-dim)]">—</span>
            {/if}
            {#if token.session_model}
              <StatusBadge tone="info" status={token.session_model} />
            {/if}
          </span>
        </div>
        <TokenDetailsDrawer
          {token}
          bind:spawnModel
          {actionPending}
          {devToolsEnabled}
          {onSpawn}
          {onRefresh}
        />
      </div>
    {/if}
  </div>
{:else}
  <tr
    draggable={totalTokens > 1 && !actionPending}
    ondragstart={(e) => onDragStart?.(e, idx)}
    ondragover={(e) => onDragOver?.(e, idx)}
    ondragleave={(e) => onDragLeave?.(e, idx)}
    ondrop={(e) => onDrop?.(e, idx)}
    ondragend={onDragEnd}
    class="transition-colors {dragging
      ? 'opacity-30 bg-[var(--fp-surface-2)]/60'
      : dragOver
        ? 'bg-[var(--fp-accent)]/15 border-y-2 border-[var(--fp-accent)]'
        : ''}"
  >
    <td class="w-[1%] whitespace-nowrap !px-2">
      <div class="inline-flex items-center gap-1">
        {#if totalTokens > 1}
          <div class="flex flex-col shrink-0 -my-1">
            <button
              type="button"
              disabled={actionPending || idx === 0}
              title={$tr("Move Up / Prioritize")}
              aria-label={$tr("Move Up")}
              onclick={() => onSwap?.(idx, idx - 1)}
              class="inline-flex items-center justify-center w-6 h-6 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface-2)] disabled:opacity-20 disabled:cursor-not-allowed transition-colors"
            >
              <ChevronUp size={13} />
            </button>
            <button
              type="button"
              disabled={actionPending || idx >= totalTokens - 1}
              title={$tr("Move Down")}
              aria-label={$tr("Move Down")}
              onclick={() => onSwap?.(idx, idx + 1)}
              class="inline-flex items-center justify-center w-6 h-6 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface-2)] disabled:opacity-20 disabled:cursor-not-allowed transition-colors"
            >
              <ChevronDown size={13} />
            </button>
          </div>
        {/if}
        <button
          type="button"
          onclick={onToggle}
          aria-expanded={expanded}
          aria-label={expanded
            ? `Collapse details for account ${idx + 1}`
            : `Expand details for account ${idx + 1}`}
          class="inline-flex items-center justify-center w-8 h-8 rounded text-[var(--fp-dim)] hover:text-[var(--fp-text)] hover:bg-[var(--fp-surface-2)] transition-colors"
        >
          {#if expanded}
            <ChevronDown size={16} />
          {:else}
            <ChevronRight size={16} />
          {/if}
        </button>
      </div>
    </td>
    <td class="min-w-[180px] w-[180px]">
      <div class="flex min-w-0 flex-col gap-1">
        <div
          class="flex w-full items-center justify-between gap-x-2 whitespace-nowrap"
        >
          <span
            class="fp-num text-xs font-semibold whitespace-nowrap text-[var(--fp-text)]"
            >Account #{idx + 1}</span
          >
          <span
            class="inline-flex items-center gap-1 text-[11px] whitespace-nowrap shrink-0 {streak.active
              ? 'text-[var(--fp-accent)]'
              : 'text-[var(--fp-dim)]'}"
            aria-label={streak.aria}
          >
            <Flame size={11} aria-hidden="true" />
            {streak.label}
          </span>
        </div>
        {#if token.email || token.account_id}
          <span
            class="text-[11px] text-[var(--fp-muted)] truncate min-w-0 max-w-[180px]"
            title={token.email || token.account_id}
          >
            {token.email || token.account_id}
          </span>
        {/if}
        {#if countryBadge}
          <span
            class="inline-flex items-center gap-1 text-[11px] whitespace-nowrap {countryBadge.tone ===
            'good'
              ? 'text-[var(--fp-accent)]'
              : 'text-[var(--fp-warning)]'}"
            aria-label={countryBadge.aria}
            data-testid="country-badge-{idx}"
          >
            <Globe size={11} aria-hidden="true" class="shrink-0" />
            {countryBadge.label}
          </span>
        {/if}
        {#if token.pinned_model}
          <span
            class="inline-flex items-center gap-1 text-[11px] text-[var(--fp-accent)] truncate min-w-0 max-w-[160px]"
            title={token.pinned_model}
          >
            <Lock size={11} aria-hidden="true" class="shrink-0" />
            <span class="truncate">{token.pinned_model}</span>
          </span>
        {/if}
      </div></td
    >
    <td class="w-[1%] whitespace-nowrap">
      <div class="flex flex-col items-start gap-1">
        <StatusBadge status={st.label} tone={st.tone} pulse={st.pulse} />
        {#if token.session_status === "active" && sessionRemaining > 0}
          <span
            class="fp-num text-[11px] text-[var(--fp-accent)] whitespace-nowrap"
            aria-label={`Session time remaining: ${sessionCountdownLabel(sessionRemaining)}`}
          >
            {sessionCountdownLabel(sessionRemaining)}
          </span>
        {:else if isExhausted(token)}
          {@const resetAt = resetTimeFor(token)}
          {@const cd = cooldownLabel(token, nowTick)}
          <span
            class="fp-num text-[11px] text-[var(--fp-warning)] whitespace-nowrap"
            title={resetAt ? `Resets at ${formatLocalDate(resetAt)}` : ""}
            aria-label={`Resets in ${cd}`}
          >
            resets in {cd}
          </span>
        {:else if token.cooldown_active}
          {@const cd = cooldownLabel(token, nowTick)}
          <span
            class="fp-num text-[11px] text-[var(--fp-muted)] whitespace-nowrap"
            aria-label={`Cooldown remaining: ${cd}`}
          >
            {cd}
          </span>
        {/if}
      </div></td
    >
    <td>
      {#if token.session_instance || token.session_model}
        <div class="flex min-w-0 flex-wrap items-center gap-3">
          <div class="flex min-w-0 flex-col items-start gap-1">
            {#if token.session_instance}
              <code
                class="fp-num block min-w-0 truncate text-xs text-[var(--fp-muted)] whitespace-nowrap select-all max-w-[120px] @min-[820px]:max-w-[240px] @min-[1100px]:max-w-[400px]"
                title={token.session_instance}>{token.session_instance}</code
              >
            {/if}
            {#if token.session_model}
              <StatusBadge tone="info" status={token.session_model} />
            {/if}
          </div>
          {#if token.session_status === "active" && token.session_instance && token.session_remaining_seconds > 0 && token.session_model}
            <Button
              variant="secondary"
              size="sm"
              class="shrink-0"
              disabled={actionPending}
              aria-label={$tr("Drop Session")}
              title={$tr("Drop Session")}
              onclick={() => onDropSession?.()}
            >
              <LogOut size={13} />
              <span class="hidden @min-[840px]:inline"
                >{$tr("Drop Session")}</span
              >
            </Button>
          {/if}
        </div>
      {:else}
        <span class="text-xs text-[var(--fp-dim)]">—</span>
      {/if}
    </td>
    <td class="text-right whitespace-nowrap">
      <div class="inline-flex items-center gap-1.5 justify-end">
        {#if token.cooldown_active}
          <Button
            variant="ghost"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("clear")}
            title={$tr("Clear cooldown")}
          >
            <Unlock size={13} />
            <span class="hidden @min-[840px]:inline">{$tr("Clear")}</span>
          </Button>
        {/if}
        {#if token.locked}
          <Button
            variant="secondary"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("unlock")}
            title={$tr("Unlock")}
          >
            <Unlock size={13} />
            <span class="hidden @min-[840px]:inline">{$tr("Unlock")}</span>
          </Button>
        {:else}
          <Button
            variant="ghost"
            size="sm"
            disabled={actionPending}
            onclick={() => onAction("lock")}
            title={$tr("Lock")}
          >
            <Lock size={13} />
            <span class="hidden @min-[840px]:inline">{$tr("Lock")}</span>
          </Button>
        {/if}
        <Button
          variant="danger"
          size="sm"
          disabled={actionPending}
          onclick={() => onAction("remove")}
          title={$tr("Remove")}
        >
          <Trash2 size={13} />
          <span class="hidden @min-[840px]:inline">{$tr("Remove")}</span>
        </Button>
      </div>
    </td>
  </tr>
  {#if expanded}
    <tr>
      <td colspan={5} class="!p-0">
        <div class="m-2">
          <TokenDetailsDrawer
            {token}
            bind:spawnModel
            {actionPending}
            {devToolsEnabled}
            {onSpawn}
            {onRefresh}
          />
        </div>
      </td>
    </tr>
  {/if}
{/if}
