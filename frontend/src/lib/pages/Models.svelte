<script>
  import { onMount } from "svelte";
  import PageShell from "../components/PageShell.svelte";
  import ModelsPanel from "../components/ModelsPanel.svelte";
  import { tr } from "../i18n.js";
  import { recordPageVisit } from "../stores/pageState.js";

  // Models — the served lane catalog (renamed from the pooled-era Plans
  // page: the plans/entitlement tabs died with the pool, and the catalog is
  // the only surface this page owns now).
  onMount(() => {
    recordPageVisit("models");
  });
</script>

<PageShell
  crumb="freelane / Admin / models.conf"
  title={$tr("Models")}
  description={$tr(
    "Served model catalog: every model a client can call, with its lane, alias and measured spec lock.",
  )}
>
  <div class="flex flex-col gap-5">
    <ModelsPanel />
  </div>
</PageShell>
