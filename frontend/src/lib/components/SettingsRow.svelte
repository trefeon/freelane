<script>
  import Button from "./Button.svelte";
  import { Minus, Plus } from "@lucide/svelte";

  /**
   * SettingsRow — Standard row template inside a settings card section.
   *
   * Formats a single setting row with:
   * - Title / label with optional status or restart-only badges
   * - Descriptive explanation
   * - Responsive alignment: mobile stacked, desktop inline (center or top aligned)
   * - Right-hand action cluster: interactive control (switch, select, input)
   *   on top with the extra slot (per-key Save) right-aligned beneath it
   *
   * @prop {string} [label=""]
   * @prop {string} [description=""]
   * @prop {'center'|'start'} [align='center'] — desktop vertical alignment of label vs control
   * @prop {boolean} [first=false] — removes top padding on first row
   * @prop {boolean} [last=false] — removes bottom padding on last row
   * @prop {"stepper"|"duration"|null} [control=null] — folded from
   *   NumberStepper/DurationPicker: renders that input in the action
   *   cluster when no children snippet is given (same markup/aria-labels)
   * @prop {string} [controlValue=""] — string-valued like the old inputs
   * @prop {number} [controlMin=0]
   * @prop {number} [controlStep=1]
   * @prop {string[]} [controlPresets=[]] — duration preset buttons
   * @prop {string} [controlAriaLabel=""] — the setting KEY, kept on the input
   * @prop {string} [controlPlaceholder=""]
   * @prop {(v: string) => void} [onControlInput=null]
   * @prop {string} [hint=""] — dim helper line under the control input
   * @prop {boolean} [controlBoxed=true] — w-56 wrapper (false = bare input)
   * @prop {string} [class=""]
   * @slot badge — badges or chips rendered next to the label
   * @slot default — interactive control rendered on top of the action cluster
   * @slot extra — per-key save control rendered right-aligned below the control
   */
  let {
    label = "",
    description = "",
    align = "center",
    first = false,
    last = false,
    class: className = "",
    control = null,
    controlValue = "",
    controlMin = 0,
    controlStep = 1,
    controlPresets = [],
    controlAriaLabel = "",
    controlPlaceholder = "",
    onControlInput = null,
    hint = "",
    controlBoxed = true,
    badge,
    children,
    extra,
  } = $props();

  // String-valued numeric nudge (was NumberStepper): clearing emits "" via
  // the input itself; minus clamps at min.
  function nudge(delta) {
    const cur =
      String(controlValue ?? "").trim() === "" ? 0 : Number(controlValue);
    const next = (Number.isFinite(cur) ? cur : 0) + delta * controlStep;
    onControlInput?.(String(Math.max(controlMin, next)));
  }
</script>

<div
  class="py-4 {first ? 'first:pt-0' : ''} {last
    ? 'last:pb-0'
    : ''} flex flex-col {align === 'start'
    ? 'md:flex-row md:items-start'
    : 'sm:flex-row sm:items-center'} justify-between gap-4 {className}"
>
  <div class="flex-1 min-w-0">
    <div class="flex flex-wrap items-center gap-2">
      {#if label}
        <span class="font-medium text-sm sm:text-base text-[var(--fp-text)]">
          {label}
        </span>
      {/if}
      {#if badge}
        {@render badge()}
      {/if}
    </div>
    {#if description}
      <p class="text-xs sm:text-sm text-text-muted mt-1 leading-relaxed">
        {description}
      </p>
    {/if}
  </div>
  <div
    class="w-full sm:w-auto sm:shrink-0 min-w-0 flex flex-col items-end gap-2"
  >
    {#if children}
      <div class="w-full sm:w-auto flex items-center justify-end gap-3">
        {@render children()}
      </div>
    {:else if control === "stepper" || control === "duration"}
      <div class={controlBoxed ? "w-full sm:w-56" : "w-full sm:w-auto"}>
        {#if control === "stepper"}
          <div class="flex items-center gap-1.5 w-full">
            <Button
              variant="secondary"
              size="sm"
              class="shrink-0"
              aria-label="Decrease {controlAriaLabel}"
              onclick={() => nudge(-1)}
            >
              <Minus size={13} />
            </Button>
            <input
              type="number"
              min={controlMin}
              step={controlStep}
              placeholder={controlPlaceholder}
              class="fp-input flex-1 min-w-12 !text-xs !py-1.5 text-center"
              aria-label={controlAriaLabel}
              value={controlValue}
              oninput={(e) => onControlInput?.(e.currentTarget.value)}
            />
            <Button
              variant="secondary"
              size="sm"
              class="shrink-0"
              aria-label="Increase {controlAriaLabel}"
              onclick={() => nudge(1)}
            >
              <Plus size={13} />
            </Button>
          </div>
        {:else}
          <div class="space-y-1.5 w-full">
            <div class="flex flex-wrap gap-1.5">
              {#each controlPresets as p (p)}
                <Button
                  variant={controlValue === p ? "primary" : "secondary"}
                  size="sm"
                  class="shrink-0"
                  aria-pressed={controlValue === p}
                  onclick={() => onControlInput?.(p)}
                >
                  {p}
                </Button>
              {/each}
            </div>
            <input
              type="text"
              placeholder={controlPlaceholder}
              class="fp-input w-full !text-xs !py-1.5 font-mono"
              aria-label={controlAriaLabel}
              value={controlValue}
              oninput={(e) => onControlInput?.(e.currentTarget.value)}
            />
          </div>
        {/if}
        {#if hint}
          <p class="text-[10px] text-[var(--fp-dim)] mt-1">{hint}</p>
        {/if}
      </div>
    {/if}
    {#if extra}
      <div class="flex justify-end">
        {@render extra()}
      </div>
    {/if}
  </div>
</div>
