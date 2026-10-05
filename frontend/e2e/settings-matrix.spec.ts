import { expect, type Page, test } from "@playwright/test";
import {
  loadFixtures,
  mockDashboard,
  mockSettingsOverlay,
  type PostedSetting,
} from "./mocks.js";
import {
  ALL_MATRIX_KEYS,
  balanceStrategySeed,
  editor,
  fullMatrixDbSeed,
  GATEWAY_KEYS,
  gotoControls,
  gotoSettings,
  HIDDEN_READONLY_KEYS,
  KEY_HOME,
  LOGGING_KEYS,
  MATRIX_LIVE_ENV,
  mockSettingsMatrix,
  POOL_CONTROLS_KEYS,
  POOL_TUNING_KEYS,
  SECURITY_KEYS,
  STRATEGY_KEYS,
  UPSTREAM_QUOTA_KEYS,
} from "./mock-settings.js";
// Settings + control-switches matrix: every catalog key with a real editor
// renders exactly once in exactly one home, and every home's editors
// instant-save through the DB overlay. One factory (mock-settings.ts) builds
// the fake backend state, one route layer (mocks.ts) serves it. Web-first
// assertions only, role/label locators, no sleeps, DAMP specs.
//
// Deliberately NOT re-pinned here (owned by siblings): the Drain/Balance
// preset write set, the Go-normalized "1m0s" echo round-trip, blank-row
// loader fallbacks (dashboard-settings.spec); the generic rejected-save
// Retry row (keys-lifecycle.spec); LOG_LEVEL/LOG_FORMAT restart copy, the
// HTTP_READ_TIMEOUT read-only row + the env-only POST 400 pins, and
// SAFE_MODE env-shadow (interactions.spec).
async function expectPosted(
  posted: PostedSetting[],
  key: string,
  value: string,
): Promise<void> {
  await expect
    .poll(() => posted.filter((p) => p.key === key).map((p) => p.value), {
      timeout: 15000,
    })
    .toContain(value);
}

async function fillKey(page: Page, key: string, value: string): Promise<void> {
  await editor(page, key).fill(value);
}

async function toggleKey(page: Page, key: string): Promise<void> {
  await page.getByRole("switch", { name: key }).click();
}

test.describe("settings matrix: single-home render", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("pool keys render once on Controls and nowhere else", async ({
    page,
  }) => {
    const poolKeys = [
      ...STRATEGY_KEYS,
      ...POOL_CONTROLS_KEYS,
      ...POOL_TUNING_KEYS,
    ];
    expect(ALL_MATRIX_KEYS.filter((k) => KEY_HOME[k] === "pool")).toEqual(
      poolKeys,
    );
    await mockSettingsMatrix(page, { seed: fullMatrixDbSeed() });

    await gotoControls(page, "tokens");
    for (const key of poolKeys) {
      await expect(
        editor(page, key),
        `${key} has exactly one editor on Pool Controls`,
      ).toHaveCount(1);
    }

    await gotoSettings(page);
    for (const key of poolKeys) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Settings`,
      ).toHaveCount(0);
    }

    await gotoControls(page, "plans");
    for (const key of poolKeys) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Usage Controls`,
      ).toHaveCount(0);
    }
  });

  test("catalog-hidden pool keys keep no editor on any surface", async ({
    page,
  }) => {
    // The removed Pool "Custom advanced" card was the only editor home of
    // these six session/cache knobs. They must not resurface as a control on
    // any surface; their read-only disclosure rows are pinned in
    // the Hidden-keys section of this spec (merged).
    await mockSettingsMatrix(page, { seed: fullMatrixDbSeed() });

    await gotoControls(page, "tokens");
    for (const key of HIDDEN_READONLY_KEYS) {
      await expect(
        editor(page, key),
        `${key} has an editor on Pool Controls`,
      ).toHaveCount(0);
    }

    await gotoControls(page, "plans");
    for (const key of HIDDEN_READONLY_KEYS) {
      await expect(
        editor(page, key),
        `${key} has an editor on Usage Controls`,
      ).toHaveCount(0);
    }

    await gotoSettings(page);
    for (const key of HIDDEN_READONLY_KEYS) {
      await expect(
        editor(page, key),
        `${key} has an editor on Settings`,
      ).toHaveCount(0);
    }
  });

  test("settings keys render once on Settings and nowhere else", async ({
    page,
  }) => {
    const settingsKeys = [...GATEWAY_KEYS, ...LOGGING_KEYS, ...SECURITY_KEYS];
    expect(ALL_MATRIX_KEYS.filter((k) => KEY_HOME[k] === "settings")).toEqual(
      settingsKeys,
    );
    await mockSettingsMatrix(page, { seed: fullMatrixDbSeed() });

    await gotoSettings(page);
    for (const key of settingsKeys) {
      await expect(
        editor(page, key),
        `${key} has exactly one editor on Settings`,
      ).toHaveCount(1);
    }

    await gotoControls(page, "tokens");
    for (const key of settingsKeys) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Pool Controls`,
      ).toHaveCount(0);
    }

    await gotoControls(page, "plans");
    for (const key of settingsKeys) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Usage Controls`,
      ).toHaveCount(0);
    }
  });

  test("usage keys render once on Usage Controls and nowhere else", async ({
    page,
  }) => {
    expect(ALL_MATRIX_KEYS.filter((k) => KEY_HOME[k] === "usage")).toEqual([
      ...UPSTREAM_QUOTA_KEYS,
    ]);
    await mockSettingsMatrix(page, { seed: fullMatrixDbSeed() });

    await gotoControls(page, "plans");
    await expect(page.getByText("Upstream & Quota")).toBeVisible();
    for (const key of UPSTREAM_QUOTA_KEYS) {
      await expect(
        editor(page, key),
        `${key} has exactly one editor on Usage Controls`,
      ).toHaveCount(1);
    }

    await gotoControls(page, "tokens");
    for (const key of UPSTREAM_QUOTA_KEYS) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Pool Controls`,
      ).toHaveCount(0);
    }

    await gotoSettings(page);
    for (const key of UPSTREAM_QUOTA_KEYS) {
      await expect(
        editor(page, key),
        `${key} has no second editor on Settings`,
      ).toHaveCount(0);
    }
  });
  test("MODELS_ALLOW lives in the Upstream & Quota card", async ({ page }) => {
    await mockSettingsMatrix(page, { seed: fullMatrixDbSeed() });
    await gotoControls(page, "plans");
    // Card-scoped: the allowlist must render inside Upstream & Quota, not
    // just somewhere on the Usage page (it was COVERED yet rendered
    // nowhere before it gained this home).
    const card = page.locator("div.bg-surface", {
      has: page.getByRole("heading", { name: "Upstream & Quota" }),
    });
    await expect(card.locator('[aria-label="MODELS_ALLOW"]')).toHaveCount(1);
    await expect(card.locator('[aria-label="MODELS_ALLOW"]')).toHaveValue(
      "deepseek/deepseek-v4-flash",
    );
  });
});

test.describe("settings matrix: edits persist via the overlay", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("strategy + pool-controls edits post their keys", async ({ page }) => {
    const { posted } = await mockSettingsMatrix(page, {
      seed: balanceStrategySeed(),
    });
    await gotoControls(page, "tokens");

    await fillKey(page, "SLOTS_PER_ACCOUNT", "4");
    await fillKey(page, "MAX_SPILL_ACCOUNTS", "1");
    await fillKey(page, "QUEUE_WAIT", "45s");
    await fillKey(page, "QUEUE_DEPTH", "32");
    await fillKey(page, "RATE_LIMIT_PER_IP", "20");

    await expectPosted(posted, "SLOTS_PER_ACCOUNT", "4");
    await expectPosted(posted, "MAX_SPILL_ACCOUNTS", "1");
    await expectPosted(posted, "QUEUE_WAIT", "45s");
    await expectPosted(posted, "QUEUE_DEPTH", "32");
    await expectPosted(posted, "RATE_LIMIT_PER_IP", "20");
    // Hand-editing the posture flips the badge to Custom...
    await expect(
      page
        .getByRole("radiogroup", { name: "Pool strategy" })
        .getByText("Custom", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("status").filter({ hasText: "QUEUE_WAIT saved" }),
    ).toBeVisible();
  });

  test("pool tuning edits post their keys", async ({ page }) => {
    const { posted } = await mockSettingsMatrix(page);
    await gotoControls(page, "tokens");

    await fillKey(page, "IDLE_ROTATION_TIMEOUT", "1h");
    await fillKey(page, "RATE_LIMIT_BURST", "40");

    await expectPosted(posted, "IDLE_ROTATION_TIMEOUT", "1h");
    await expectPosted(posted, "RATE_LIMIT_BURST", "40");
    // The removed card's keys are read-only now: no editor means no write,
    // even though the mock overlay would happily accept them.
    const keys = posted.map((p) => p.key);
    for (const key of HIDDEN_READONLY_KEYS) {
      expect(keys).not.toContain(key);
    }
  });

  test("gateway + logging + security edits post their keys", async ({
    page,
  }) => {
    const { posted } = await mockSettingsMatrix(page);
    await gotoSettings(page);

    await toggleKey(page, "SAFE_MODE");
    // HTTP_READ_TIMEOUT is env-only (data-architecture decision): the
    // Gateway card renders it read-only with an env-note — no select, no
    // POST, never a save-success copy.
    await expect(
      page.getByRole("combobox", { name: "HTTP_READ_TIMEOUT" }),
    ).toHaveCount(0);
    await expect(
      page.getByText("the reader never consults the overlay").first(),
    ).toBeVisible();
    await editor(page, "LOG_LEVEL").selectOption("warn");
    await toggleKey(page, "DEBUG_DUMP");
    await toggleKey(page, "DEVTOOLS_ENABLED");
    await toggleKey(page, "LOG_ACCESS");
    await editor(page, "LOG_FORMAT").selectOption("json");
    await fillKey(page, "CORS_ALLOWED_ORIGIN", "https://example.com");
    await toggleKey(page, "DASHBOARD_REQUIRE_LOGIN");

    await expectPosted(posted, "SAFE_MODE", "false");
    await expectPosted(posted, "LOG_LEVEL", "warn");
    await expectPosted(posted, "DEBUG_DUMP", "true");
    await expectPosted(posted, "DEVTOOLS_ENABLED", "true");
    await expectPosted(posted, "LOG_ACCESS", "false");
    await expectPosted(posted, "LOG_FORMAT", "json");
    await expectPosted(posted, "CORS_ALLOWED_ORIGIN", "https://example.com");
    await expectPosted(posted, "DASHBOARD_REQUIRE_LOGIN", "false");
    await expect(
      page
        .getByRole("status")
        .filter({ hasText: "DEBUG_DUMP saved" })
        .filter({ hasText: "restart" }),
    ).toBeVisible();
    await expect(
      page.getByRole("status").filter({ hasText: "SAFE_MODE saved" }),
    ).toBeVisible();
  });

  test("upstream edits post their keys", async ({ page }) => {
    const { posted } = await mockSettingsMatrix(page);
    await gotoControls(page, "plans");

    await toggleKey(page, "CACHE_CONTROL_INJECTION");
    await toggleKey(page, "COMPRESS_PROMPT");
    await toggleKey(page, "MODELS_HIDE_UNAVAILABLE");
    await fillKey(page, "REGISTRY_REFRESH", "12h");
    await fillKey(page, "MODELS_ALLOW", "deepseek/deepseek-v4-flash");
    await toggleKey(page, "REASONING_IN_CONTENT");

    await expectPosted(posted, "CACHE_CONTROL_INJECTION", "false");
    await expectPosted(posted, "COMPRESS_PROMPT", "true");
    await expectPosted(posted, "MODELS_HIDE_UNAVAILABLE", "true");
    await expectPosted(posted, "REGISTRY_REFRESH", "12h");
    await expectPosted(posted, "MODELS_ALLOW", "deepseek/deepseek-v4-flash");
    await expectPosted(posted, "REASONING_IN_CONTENT", "true");
    await expect(
      page.getByRole("status").filter({ hasText: "REGISTRY_REFRESH saved" }),
    ).toBeVisible();
  });
});

test.describe("settings matrix: threshold slider and overlay states", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("balance threshold slider spans 5-300s and writes QUEUE_WAIT", async ({
    page,
  }) => {
    const { posted } = await mockSettingsMatrix(page, {
      seed: balanceStrategySeed(),
    });
    await gotoControls(page, "tokens");
    const slider = page.locator(
      'input[type="range"][aria-label="Balance threshold (QUEUE_WAIT)"]',
    );
    await expect(slider).toBeVisible();
    await expect(slider).toHaveAttribute("min", "5");
    await expect(slider).toHaveAttribute("max", "300");
    await slider.evaluate((el) => {
      const input = el as HTMLInputElement;
      input.value = "300";
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await expectPosted(posted, "QUEUE_WAIT", "300s");
    // The slider and the picker are two inputs onto the one QUEUE_WAIT row.
    await expect(editor(page, "QUEUE_WAIT")).toHaveValue("300s");
    // Drain hides the slider and takes the badge.
    await page.getByRole("radio", { name: "Drain", exact: true }).click();
    await expect(
      page.getByRole("radio", { name: "Drain", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    await expect(slider).toHaveCount(0);
  });

  test("saved db rows win the display over file defaults", async ({ page }) => {
    const { posted } = await mockSettingsMatrix(page, {
      envText: `${MATRIX_LIVE_ENV}QUEUE_WAIT=5s\nRATE_LIMIT_PER_IP=0\n`,
      seed: [
        { key: "QUEUE_WAIT", value: "45s", source: "db" },
        { key: "RATE_LIMIT_PER_IP", value: "20", source: "db" },
      ],
    });
    await gotoControls(page, "tokens");
    await expect(editor(page, "QUEUE_WAIT")).toHaveValue("45s");
    await expect(editor(page, "RATE_LIMIT_PER_IP")).toHaveValue("20");
    await expect(
      page.getByText("saved value", { exact: true }).first(),
    ).toBeVisible();
  });

  test("env-shadowed pool row keeps its override note after save", async ({
    page,
  }) => {
    const { posted } = await mockSettingsMatrix(page, {
      seed: [{ key: "QUEUE_WAIT", value: "45s", source: "env" }],
    });
    await gotoControls(page, "tokens");
    await expect(
      page.getByText("overridden by process env", { exact: true }).first(),
    ).toBeVisible();

    await fillKey(page, "QUEUE_WAIT", "50s");
    await expectPosted(posted, "QUEUE_WAIT", "50s");
    await expect(
      page.getByRole("status").filter({ hasText: "Overridden by process env" }),
    ).toBeVisible();
  });

  test("degraded Controls tab is honest and saves nothing", async ({
    page,
  }) => {
    const { posted } = await mockSettingsMatrix(page, { degraded: true });
    await gotoControls(page, "tokens");
    await expect(
      page.getByText("DB overlay unavailable").first(),
    ).toBeVisible();
    await expect(
      page.getByText("overlay offline — per-key save unavailable").first(),
    ).toBeVisible();

    await fillKey(page, "SLOTS_PER_ACCOUNT", "4");
    // The debounced write never fires while the store is offline.
    await expect.poll(() => posted.length).toBe(0);
    await expect(page.getByRole("status")).toHaveCount(0);
  });
});

// ── Merged from settings-hidden-keys.spec.ts (same Settings page) ──

// The Settings page is a read-only view of the effective configuration: no
// dashboard save flow POSTs /admin/config any more (that endpoint stays as
// the server-side break-glass editor, reachable from curl and
// curl — the Client API Keys editor included, now overlay-first) and the
// page never prints a Secret:true value. Keys the catalog hides from the
// cards (environment-only / restart-only / deprecated) stay addressable in
// the "Hidden keys" disclosure, so "hidden" can never mean "stranded and
// invisible" again.

const SETTINGS = "http://127.0.0.1:4173/admin/#settings";
const TOKENS = "http://127.0.0.1:4173/admin/#tokens";

// Planted secret values. The page's payload legitimately carries secret
// material: GET /admin/api/config returns the live .env export in
// env_content, and GET /admin/api/settings echoes the saved literal of a
// db-tier row. Both are asserted below as non-vacuous inputs, so the
// absence checks prove the DOM stayed clean, not that the fixture was.
const SECRET_SENTINELS: Record<string, string> = {
  AUTH_TOKENS: "SENTINEL-AUTH-TOKENS-9f13",
  API_KEYS: "SENTINEL-API-KEYS-9f13",
  ADMIN_TOKEN: "SENTINEL-ADMIN-TOKEN-9f13",
  WEBHOOK_URL: "https://hooks.invalid/SENTINEL-WEBHOOK-9f13",
};

// The one hidden catalog key with a dedicated display elsewhere in the
// dashboard: the Gateway card shows HTTP_READ_TIMEOUT read-only (env-only,
// no editor). It must keep that row and must not be duplicated into the
// hidden-keys disclosure. Every other hidden key — the pool session/cache
// knobs the removed "Custom advanced" card used to edit included — belongs
// in the disclosure.
const OWNED_ELSEWHERE = ["HTTP_READ_TIMEOUT"];

type CatalogEntry = {
  key: string;
  hidden?: boolean;
  secret?: boolean;
};

function withSecretSentinels(base: unknown) {
  const fixture = base as {
    env_content?: string;
    effective?: Array<{ key: string; value: string; secret: boolean }>;
  };
  return {
    ...fixture,
    env_content:
      Object.entries(SECRET_SENTINELS)
        .map(([key, value]) => `${key}=${value}`)
        .join("\n") + "\n",
    effective: [
      ...(fixture.effective ?? []),
      ...Object.entries(SECRET_SENTINELS).map(([key, value]) => ({
        key,
        value,
        secret: true,
      })),
    ],
  };
}

test.describe("settings hidden keys", () => {
  test("never renders a Secret:true catalog value", async ({ page }) => {
    const fixtures = loadFixtures();
    const config = withSecretSentinels(fixtures.config);
    await mockDashboard(page, fixtures, { config });
    // Hostile overlay: a db-tier row for every secret key, echoing the raw
    // literal (exactly what a saved-value GET answers).
    await mockSettingsOverlay(page, [], {
      seed: Object.entries(SECRET_SENTINELS).map(([key, value]) => ({
        key,
        value,
        source: "db",
        secret: true,
      })),
    });

    await page.goto(SETTINGS);
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();

    // Non-vacuity: the payload the page consumed carried every sentinel.
    for (const [key, value] of Object.entries(SECRET_SENTINELS)) {
      expect(config.env_content, `${key} missing from payload`).toContain(
        value,
      );
    }

    // The hidden-keys disclosure is opened too: nothing it (or a closed
    // <details>) holds may carry a secret value.
    await page.getByTestId("hidden-keys-toggle").click();
    const html = await page.locator("#app").innerHTML();
    for (const [key, value] of Object.entries(SECRET_SENTINELS)) {
      expect(html, `${key} value reached the DOM`).not.toContain(value);
    }
    // Secret keys are never addressable rows of the disclosure.
    for (const key of Object.keys(SECRET_SENTINELS)) {
      await expect(page.locator(`[data-setting-key="${key}"]`)).toHaveCount(0);
    }
  });

  test("every hidden non-secret catalog key is reachable, none is stranded", async ({
    page,
  }) => {
    const fixtures = loadFixtures();
    await mockDashboard(page, fixtures);
    await mockSettingsOverlay(page, []);

    await page.goto(SETTINGS);
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();

    const catalog = fixtures.configMeta as CatalogEntry[];
    const hiddenNonSecret = catalog
      .filter((e) => e.hidden && !e.secret)
      .map((e) => e.key);
    const inSection = hiddenNonSecret.filter(
      (k) => !OWNED_ELSEWHERE.includes(k),
    );

    await page.getByTestId("hidden-keys-toggle").click();
    await expect(page.getByTestId("hidden-keys-count")).toHaveText(
      String(inSection.length),
    );
    for (const key of inSection) {
      await expect(
        page.locator(`[data-setting-key="${key}"]`),
        `${key} is stranded: no row in the hidden-keys section`,
      ).toHaveCount(1);
    }
    // The section is exactly the un-edited remainder: one row per key, and
    // the one exception stays with its own dedicated display.
    await expect(page.locator("[data-setting-key]")).toHaveCount(
      inSection.length,
    );
    for (const owned of OWNED_ELSEWHERE) {
      await expect(page.locator(`[data-setting-key="${owned}"]`)).toHaveCount(
        0,
      );
    }
    // The six pool session/cache knobs the removed "Custom advanced" card
    // used to edit: catalog-hidden now, so this disclosure is their one home
    // (the count above derives from the fixture; this pins the roster, so a
    // key that silently stopped being hidden cannot pass as "moved").
    for (const key of HIDDEN_READONLY_KEYS) {
      await expect(
        page.locator(`[data-setting-key="${key}"]`),
        `${key} is stranded: no row in the hidden-keys section`,
      ).toHaveCount(1);
    }
    // HTTP_READ_TIMEOUT is env-only: read-only row with an env-note here,
    // no combobox anywhere on the page.
    await expect(
      page.getByRole("combobox", { name: "HTTP_READ_TIMEOUT" }),
    ).toHaveCount(0);
    await expect(
      page.getByText("the reader never consults the overlay").first(),
    ).toBeVisible();

    // The Pool page lost those rows with the card: no editor anchor and no
    // disclosure row there, while the rest of the Controls tab still paints
    // (the absence check is not vacuous).
    await page.goto(TOKENS);
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radiogroup", { name: "Pool strategy" }),
    ).toBeVisible();
    await expect(page.getByText("Pool Tuning")).toBeVisible();
    // The card itself is gone, not merely filtered: no heading, no rows.
    await expect(
      page.getByText("Custom advanced", { exact: true }),
    ).toHaveCount(0);
    for (const key of HIDDEN_READONLY_KEYS) {
      await expect(
        page.locator(`#setting-${key}`),
        `${key} still renders a Pool-page row`,
      ).toHaveCount(0);
      await expect(
        page.locator(`[data-setting-key="${key}"]`),
        `${key} still renders a Pool-page disclosure row`,
      ).toHaveCount(0);
    }
  });

  test("the break-glass raw .env editor is gone from Settings", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, [], { degraded: true });

    await page.goto(SETTINGS);
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    // The degraded banner still names the offline store, but no longer
    // promises an editor that would have written the file around it.
    await expect(page.getByText("DB overlay unavailable")).toBeVisible();
    await expect(page.getByText(/emergency/i)).toHaveCount(0);

    await expect(page.locator("#emergency-raw-env")).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Save raw .env" }),
    ).toHaveCount(0);
    // No whole-file writer control survives anywhere on the page.
    await expect(page.locator("#app textarea")).toHaveCount(0);
  });

  test("db-tier rows offer Reset, env-tier rows stay read-only", async ({
    page,
  }) => {
    const posted: PostedSetting[] = [];
    await mockDashboard(page, loadFixtures());
    const overlay = await mockSettingsOverlay(page, posted, {
      seed: [
        { key: "LISTEN_ADDR", value: "0.0.0.0:9999", source: "db" },
        { key: "COST_MODE", value: "sentinel-env-tier-loses", source: "env" },
      ],
    });

    await page.goto(SETTINGS);
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    await page.getByTestId("hidden-keys-toggle").click();

    // Saved (db) row: effective value + saved marker + working Reset.
    const listenRow = page.locator('[data-setting-key="LISTEN_ADDR"]');
    await expect(listenRow).toContainText("0.0.0.0:9999");
    await expect(listenRow).toContainText("saved value");
    await listenRow.getByRole("button", { name: "Reset" }).click();
    await expect.poll(() => overlay.deleted).toEqual(["LISTEN_ADDR"]);

    // env row: the process environment wins, so the row shows the payload's
    // effective value — a literal that only exists on the env tier never
    // paints into the row — states the override, and offers no Reset (there
    // is no saved value to remove).
    const costRow = page.locator('[data-setting-key="COST_MODE"]');
    await expect(costRow).toContainText("free");
    await expect(costRow).toContainText("overridden by process env");
    await expect(costRow).not.toContainText("sentinel-env-tier-loses");
    await expect(costRow.getByRole("button", { name: "Reset" })).toHaveCount(0);

    // default-tier row: the catalog default is the effective value.
    await expect(
      page.locator('[data-setting-key="REQUEST_TIMEOUT"]'),
    ).toContainText("15m");
    // The disclosure is a reader, never a writer.
    expect(posted).toHaveLength(0);
  });
});
