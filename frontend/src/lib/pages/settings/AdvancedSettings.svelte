<script>
  import { onMount } from "svelte";
  import SettingsCard from "../../components/SettingsCard.svelte";
  import SettingsRow from "../../components/SettingsRow.svelte";
  import ToggleSwitch from "../../components/ToggleSwitch.svelte";
  import DbOverrideSave from "../../components/DbOverrideSave.svelte";
  import { SlidersHorizontal } from "@lucide/svelte";
  import { tr } from "../../i18n.js";
  import { parseEnv } from "../../utils/env.js";

  /**
   * Advanced settings: every catalog key the curated sections do not own.
   * Rows render generically from /admin/api/config/meta (bool → switch,
   * select → dropdown, int → number, text/list → input) with the catalog
   * default and restart-only badges. Secrets never reach this list (the
   * catalog flags them; Tokens/Security own their surfaces).
   *
   * @prop {Array} meta - config catalog entries
   * @prop {Record<string, string>} formValues
   * @prop {string} rawText
   * @prop {Record<string, string>} [sources] - ADR-0019 source tiers
   * @prop {(key: string) => Promise<void>} [onReset] - saved-value reset
   * @prop {(() => Promise<void>) | null} [onSaved] - parent refetch after a
   *   per-key save
   * @prop {string} [query] - settings key-search text; hides non-matching rows
   * @prop {(n: number) => void} [onMatchCount] - reports the visible-row count to the parent
   *   global empty state
   * @prop {Array<string> | null} [onlyGroups] - null renders every group,
   *   otherwise only the listed catalog group ids (e.g. ["pool"])
   * @prop {Array<string> | null} [onlyKeys] - explicit white-list of catalog
   *   keys this card owns; it WINS over the COVERED set, the group filter,
   *   and the catalog `hidden` flag (secrets never render)
   * @prop {string} [cardTitle] - card heading, translated at render
   * @prop {string} [cardDescription] - card subheading, translated at render
   * @prop {boolean} [degraded=false] - settings store offline: rows render
   *   an honest offline note and stay read-only for saves
   */
  let {
    meta = [],
    formValues,
    rawText = "",
    onField,
    sources = {},
    onReset = null,
    onSaved = null,
    query = "",
    onMatchCount = null,
    onlyGroups = null,
    onlyKeys = null,
    cardTitle = "Advanced",
    cardDescription = "Every remaining tunable with its decided default. Restart-only keys need a container restart; the rest apply on save.",
    degraded = false,
  } = $props();
  // Keys owned by the curated section components above (Access and
  // Security, Gateway, LogLevel, Model Output): Advanced shows everything
  // else the catalog exposes that no other card claims.
  const COVERED = new Set([
    "DASHBOARD_REQUIRE_LOGIN",
    "HTTP_READ_TIMEOUT",
    "LOG_LEVEL",
    "REASONING_IN_CONTENT",
  ]);

  // Display titles per catalog group id. The `pool` group id survives in the
  // config catalog (it now holds the client-facing keys: API_KEYS and the
  // rate limits), so the section title says what it means in the lane era.
  const GROUP_TITLES = {
    general: "General",
    pool: "Client Access",
    upstream: "Upstream",
    security: "Security",
  };
  let env = $derived(parseEnv(rawText));
  let rows = $derived(
    (meta ?? []).filter((e) => {
      if (!e || !e.key || e.secret) return false;
      // An explicit white-list wins over every other rule: the caller names
      // the exact keys its card owns, so COVERED, the group filter, and the
      // catalog `hidden` flag cannot drop them.
      if (onlyKeys) return onlyKeys.includes(e.key);
      return (
        !e.hidden &&
        !COVERED.has(e.key) &&
        (!onlyGroups || onlyGroups.includes(e.group))
      );
    }),
  );
  let groups = $derived.by(() => {
    const seen = [];
    for (const e of filtered) {
      if (!seen.includes(e.group)) seen.push(e.group);
    }
    return seen;
  });

  // Key search across every remaining catalog key (key + label + description,
  // case-insensitive substring). Groups with no matches vanish with their
  // rows; an empty query renders exactly as before.
  let q = $derived(query.trim().toLowerCase());
  let filtered = $derived(
    !q
      ? rows
      : rows.filter((e) =>
          `${e.key} ${labelFor(e.key)} ${e.description ?? ""}`
            .toLowerCase()
            .includes(q),
        ),
  );
  $effect(() => {
    onMatchCount?.(filtered.length);
  });

  function labelFor(key) {
    return key
      .toLowerCase()
      .split("_")
      .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
      .join(" ");
  }
  function val(key, entry) {
    const v = formValues[key];
    if (v !== undefined && v !== null && v !== "") return String(v);
    return entry?.default ?? "";
  }
  function boolVal(key, entry) {
    const v = val(key, entry);
    if (v === "") return (entry?.default ?? "true") !== "false";
    return v !== "false";
  }
  // Deep-link focus from cross-page jump links: a link stashes a catalog
  // key in sessionStorage, then routes here.
  let pendingFocusKey = $state("");
  onMount(() => {
    try {
      pendingFocusKey = sessionStorage.getItem("fp-settings-focus") ?? "";
      sessionStorage.removeItem("fp-settings-focus");
    } catch {
      /* storage blocked: no deep focus, page still renders */
    }
  });
  $effect(() => {
    const rowCount = rows.length;
    if (!pendingFocusKey || rowCount === 0) return;
    const key = pendingFocusKey;
    pendingFocusKey = "";
    requestAnimationFrame(() => {
      // Scope to the row's own labeled control: the row also hosts the
      // per-key DbOverrideSave cluster (Reset + status), so a bare
      // "input, button" selector would focus Reset instead of the control.
      const el = document.getElementById(`setting-${key}`);
      const control = el?.querySelector(`[aria-label="${CSS.escape(key)}"]`);
      if (!el || !(control instanceof HTMLElement)) return;
      el.scrollIntoView({ block: "center" });
      control.focus({ preventScroll: true });
    });
  });
</script>

{#if !q || filtered.length > 0}
  <SettingsCard title={$tr(cardTitle)} description={$tr(cardDescription)}>
    {#snippet icon()}
      <SlidersHorizontal size={20} />
    {/snippet}
    {#snippet actions()}
      {#if q}
        <span
          role="status"
          class="text-[11px] font-mono text-[var(--fp-dim)] shrink-0"
          >{$tr("{visible} of {total}", {
            visible: filtered.length,
            total: rows.length,
          })}</span
        >
      {/if}
    {/snippet}

    {#if rows.length === 0}
      <p class="text-xs text-[var(--fp-dim)]">
        {$tr("No advanced keys exposed by the catalog.")}
      </p>
    {:else}
      {#each groups as group, gi (group)}
        {#if gi > 0}
          <p
            class="text-xs font-semibold uppercase tracking-wider text-[var(--fp-muted)] pt-4"
          >
            {GROUP_TITLES[group] ?? group}
          </p>
        {/if}
        {#each filtered.filter((e) => e.group === group) as entry, ei (entry.key)}
          {@const isFirst = gi === 0 && ei === 0}
          <!-- Stable anchor for cross-page jump links (fp-settings-focus). -->
          <div id="setting-{entry.key}" class="scroll-mt-24">
            <SettingsRow
              first={isFirst}
              label={labelFor(entry.key)}
              description={entry.description ?? ""}
              control={entry.kind === "int" ? "stepper" : null}
              controlValue={val(entry.key, entry)}
              controlAriaLabel={entry.key}
              controlPlaceholder={entry.default ?? ""}
              controlBoxed={false}
              onControlInput={(v) => onField(entry.key, v)}
            >
              {#snippet badge()}
                <code
                  class="text-[10px] px-1.5 py-0.5 rounded bg-[var(--fp-surface-2)] text-[var(--fp-dim)] font-mono"
                  >{entry.key}</code
                >
                {#if !env[entry.key]}
                  <span
                    class="text-[10px] px-1.5 py-0.5 rounded-[var(--fp-radius-sm)] border border-[var(--fp-border)] bg-[var(--fp-surface-2)] text-[var(--fp-dim)] font-semibold uppercase tracking-wider shrink-0"
                    >{$tr("default")}</span
                  >
                {/if}
                {#if entry.restart_only}
                  <span
                    class="text-[10px] text-[var(--fp-dim)] lowercase shrink-0"
                    >{$tr("(needs restart)")}</span
                  >
                {/if}
              {/snippet}
              {#snippet extra()}
                <DbOverrideSave
                  settingKey={entry.key}
                  value={val(entry.key, entry)}
                  restartOnly={entry.restart_only}
                  source={sources[entry.key]}
                  {onReset}
                  {onSaved}
                  {degraded}
                />
              {/snippet}
              {#if entry.kind === "bool"}
                <ToggleSwitch
                  checked={boolVal(entry.key, entry)}
                  ariaLabel={entry.key}
                  onchange={(v) => onField(entry.key, v ? "true" : "false")}
                />
              {:else if entry.kind === "select"}
                <select
                  class="fp-select"
                  value={val(entry.key, entry)}
                  aria-label={entry.key}
                  onchange={(e) => onField(entry.key, e.currentTarget.value)}
                >
                  {#each entry.enum ?? [] as opt (opt)}
                    <option value={opt}>{opt}</option>
                  {/each}
                </select>
              {:else}
                <input
                  type="text"
                  class="fp-input fp-mono"
                  value={val(entry.key, entry)}
                  title={val(entry.key, entry)}
                  aria-label={entry.key}
                  placeholder={entry.default ?? ""}
                  oninput={(e) => onField(entry.key, e.currentTarget.value)}
                />
              {/if}
            </SettingsRow>
          </div>
        {/each}
      {/each}
    {/if}
  </SettingsCard>
{/if}
