import { test, expect } from "@playwright/test";
import {
  loadFixtures,
  mockDashboard,
  mockSettingsOverlay,
  type PostedSetting,
} from "./mocks.js";
test.describe("dashboard settings (hermetic mocks)", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("Settings and pages render catalog groups, toggled bool saves to .env", async ({
    page,
  }) => {
    const f = loadFixtures();
    const configWithContent = {
      ...f.config,
      env_content:
        "LISTEN_ADDR=127.0.0.1:3457\nAUTH_TOKENS=tok0,tok1\nAPI_KEYS=sk-local-xyz\nSAFE_MODE=true\nLOG_LEVEL=info\n",
      has_env_file: true,
      effective: [
        { key: "LISTEN_ADDR", value: "127.0.0.1:3457", secret: false },
        { key: "AUTH_TOKENS", value: "2 token(s)", secret: true },
        { key: "API_KEYS", value: "1 key(s)", secret: true },
        { key: "ADMIN_TOKEN", value: "set", secret: true },
        { key: "SAFE_MODE", value: "true", secret: false },
        { key: "LOG_LEVEL", value: "info", secret: false },
        { key: "COST_MODE", value: "free", secret: false },
        { key: "MAX_MESSAGES_PER_DAY", value: "0", secret: false },
      ],
    };
    await mockDashboard(page, f, { configWithApiKeys: configWithContent });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    // Group cards moved to their pages: Settings keeps General (Gateway),
    // Security leftovers, and the three link-out stubs.
    await expect(page.getByRole("heading", { name: "General" })).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Security", exact: true }),
    ).toBeVisible();
    // A documented bool renders as a switch; effective value drives it.
    const safeMode = page.getByRole("switch", { name: "SAFE_MODE" });
    await expect(safeMode).toBeVisible();
    await expect(safeMode).toHaveAttribute("aria-checked", "true");
    // HTTP_READ_TIMEOUT is env-only (data-architecture decision): the
    // Gateway card renders it read-only with an env-note — no combobox.
    await expect(
      page.getByRole("combobox", { name: "HTTP_READ_TIMEOUT" }),
    ).toHaveCount(0);
    await expect(
      page.getByText("the reader never consults the overlay").first(),
    ).toBeVisible();

    // Toggling instant-saves the key to the overlay (debounced ~400ms).
    await safeMode.click();
    await expect(safeMode).toHaveAttribute("aria-checked", "false");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "SAFE_MODE" && p.value === "false"),
      )
      .toBe(true);

    // Reload keeps the toggled value: GET reflects the POSTed overlay row.
    await page.reload();
    await expect(
      page.getByRole("switch", { name: "SAFE_MODE" }),
    ).toHaveAttribute("aria-checked", "false");
    await expect(
      page.getByRole("combobox", { name: "HTTP_READ_TIMEOUT" }),
    ).toHaveCount(0);
  });

  test("Pool controls render relocated policy keys and save", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    // Queue posture moved from Settings Traffic to the Pool page's Controls
    // tab: the slots-per-account stepper lives there; secrets never reach
    // the advanced list.
    await page.getByRole("button", { name: "Strategy" }).click();
    const slots = page.locator('input[aria-label="SLOTS_PER_ACCOUNT"]');
    await expect(page.getByText("ADMIN_TOKEN", { exact: true })).toHaveCount(0);
    await expect(slots).toBeVisible();
    // Editing instant-saves the key to the overlay (debounced ~400ms).
    await slots.fill("4");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "SLOTS_PER_ACCOUNT" && p.value === "4"),
      )
      .toBe(true);
    await expect(
      page.getByRole("status").filter({ hasText: "SLOTS_PER_ACCOUNT saved" }),
    ).toBeVisible();

    // Reload keeps the row visible: GET reflects the POSTed overlay row.
    await page.reload();
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.locator('input[aria-label="SLOTS_PER_ACCOUNT"]'),
    ).toBeVisible();
  });

  test("Usage controls render routing keys and save", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await metaResp;
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    // Controls tab: the reasoning-format switch lives there, keyed by
    // badge; secrets never surface.
    await page.getByRole("button", { name: "Routing" }).click();
    await expect(
      page.getByText("REASONING_IN_CONTENT", { exact: true }).first(),
    ).toBeVisible();
    await expect(
      page.getByRole("switch", { name: "REASONING_IN_CONTENT" }),
    ).toBeVisible();
    // Toggling instant-saves the key to the overlay (debounced ~400ms).
    await page.getByRole("switch", { name: "REASONING_IN_CONTENT" }).click();
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() => posted.some((p) => p.key === "REASONING_IN_CONTENT"))
      .toBe(true);
    await expect(
      page
        .getByRole("status")
        .filter({ hasText: "REASONING_IN_CONTENT saved" }),
    ).toBeVisible();
  });

  test("Pool Controls tab renders pool tuning keys and saves", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    // Pool-group keys moved from Settings Advanced to the Pool Controls
    // tab: pool-tuning rows render in the Pool Tuning card, while every
    // MATURITY_* key lives only on the Warming tab's Streak Maintenance
    // card (single address, no Pool Tuning dupe). QUOTA_AUTO_PROBE is gone
    // with the excised prober, so RATE_LIMIT_BURST stands in as the
    // catalog-rendered pool row.
    await expect(page.getByText("Pool Tuning")).toBeVisible();
    await expect(
      page.getByText("MATURITY_ENABLED", { exact: true }),
    ).toHaveCount(0);
    await expect(
      page.getByText("RATE_LIMIT_BURST", { exact: true }).first(),
    ).toBeVisible();
    // Settings no longer renders pool rows: only the Security leftover.
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await expect(
      page.getByText("MATURITY_ENABLED", { exact: true }),
    ).toHaveCount(0);
    await expect(
      page.getByText("CORS_ALLOWED_ORIGIN", { exact: true }).first(),
    ).toBeVisible();
  });

  test("Pool strategy preset switch writes the four owned keys", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    // Catalog defaults (30s / 16) already read as Balance.
    const drain = page.getByRole("radio", { name: "Drain", exact: true });
    const balance = page.getByRole("radio", { name: "Balance", exact: true });
    await expect(
      page.getByText("Pool Strategy", { exact: true }),
    ).toBeVisible();
    await expect(balance).toHaveAttribute("aria-checked", "true");
    // A Drain tap calls onField for the four preset-written owned keys
    // (PIN_MODEL is owned but never preset-written), but the card's own
    // rows only POST changed values (no write without change): exactly
    // QUEUE_WAIT and QUEUE_DEPTH leave Balance behind.
    await drain.click();
    await expect(drain).toHaveAttribute("aria-checked", "true");
    await expect
      .poll(() => posted.filter((p) => p.key === "QUEUE_WAIT").length)
      .toBeGreaterThan(0);
    await expect
      .poll(() => posted.filter((p) => p.key === "QUEUE_DEPTH").length)
      .toBeGreaterThan(0);
    const keys = posted.map((p) => p.key);
    expect(keys).toContain("QUEUE_WAIT");
    expect(keys).toContain("QUEUE_DEPTH");
    expect(posted.find((p) => p.key === "QUEUE_WAIT")?.value).toBe("300s");
    expect(posted.find((p) => p.key === "QUEUE_DEPTH")?.value).toBe("1024");
    expect(keys).not.toContain("ROUTING_SMART");
    expect(keys).not.toContain("TOKEN_ROTATION");
    expect(keys).not.toContain("RATE_LIMIT_FAILOVER");
    expect(keys).not.toContain("TOKEN_MAX_CONCURRENT");
    expect(keys).not.toContain("MODEL_LOCKS");
    expect(keys).not.toContain("SESSION_IDLE_END");

    // Reload keeps Drain: the rows pin their display through the post-save
    // refetches, so no stale file default is re-posted after the tap.
    await page.reload();
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radio", { name: "Drain", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    // The owned rows are the card's own editors now, and they carry the
    // saved Drain values after the reload.
    await expect(page.locator('input[aria-label="QUEUE_WAIT"]')).toHaveValue(
      "300s",
    );
    await expect(page.locator('input[aria-label="QUEUE_DEPTH"]')).toHaveValue(
      "1024",
    );
  });

  test("Balance threshold slider shows only in Balance and persists QUEUE_WAIT", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    const slider = page.locator(
      'input[type="range"][aria-label="Balance threshold (QUEUE_WAIT)"]',
    );
    await expect(slider).toBeVisible();
    // In-range moves keep the Balance badge (never flip to Custom).
    await slider.evaluate((el) => {
      const input = el as HTMLInputElement;
      input.value = "90";
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_WAIT" && p.value === "90s"),
      )
      .toBe(true);
    await expect(
      page.getByRole("status").filter({ hasText: "QUEUE_WAIT saved" }),
    ).toBeVisible();
    // The slider and the picker are two inputs onto the ONE QUEUE_WAIT row
    // in the strategy card: the drag lands as that row's value (one writer),
    // it does not spawn a second POST path.
    await expect(page.locator('input[aria-label="QUEUE_WAIT"]')).toHaveValue(
      "90s",
    );
    // Drain hides the slider.
    await page.getByRole("radio", { name: "Drain", exact: true }).click();
    await expect(slider).toHaveCount(0);
  });

  test("Editing an owned key flips the badge to Custom with reset", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    // Hand-editing one owned key (queue depth) flips to Custom.
    await page.locator('input[aria-label="QUEUE_DEPTH"]').fill("32");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_DEPTH" && p.value === "32"),
      )
      .toBe(true);
    await expect(
      page.getByRole("button", { name: "Reset to Balance" }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Reset to Drain" }),
    ).toBeVisible();
    // Reset restores the Balance four (threshold back to its 60s default).
    await page.getByRole("button", { name: "Reset to Balance" }).click();
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    await expect
      .poll(
        () =>
          posted.filter((p) => p.key === "QUEUE_DEPTH" && p.value === "16")
            .length,
      )
      .toBeGreaterThan(0);
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_WAIT" && p.value === "15s"),
      )
      .toBe(true);
    // The card's own rows display the restored preset values.
    await expect(page.locator('input[aria-label="QUEUE_DEPTH"]')).toHaveValue(
      "16",
    );
    await expect(page.locator('input[aria-label="QUEUE_WAIT"]')).toHaveValue(
      "15s",
    );
  });

  test("Pool strategy survives a Go-normalized echo in ONE click each way", async ({
    page,
  }) => {
    // Regression for the two-click bug: the gateway used to serve the
    // Go-normalized effective duration ("1m0s") for saved rows, which the
    // badge could not round-trip — the first Balance tap landed as Custom
    // and only the second tap settled. The mock models the real echo by
    // answering the post-refetch GET with "1m0s" for QUEUE_WAIT; the
    // frontend compound parser must still read Balance after ONE click,
    // Drain→Balance→Drain, with reload persistence.
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    const drain = page.getByRole("radio", { name: "Drain", exact: true });
    const balance = page.getByRole("radio", { name: "Balance", exact: true });
    await expect(balance).toHaveAttribute("aria-checked", "true");
    // Drain in one click (values + badge agree without a second tap).
    await drain.click();
    await expect(drain).toHaveAttribute("aria-checked", "true");
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_DEPTH" && p.value === "1024"),
      )
      .toBe(true);
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_WAIT" && p.value === "300s"),
      )
      .toBe(true);
    await expect(drain).toHaveAttribute("aria-checked", "true");
    // Back to Balance in one click; the queued post-refetch echoes "1m0s"
    // (Go-normalized) and the badge must stay Balance regardless.
    await balance.click();
    await expect(balance).toHaveAttribute("aria-checked", "true");
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_DEPTH" && p.value === "16"),
      )
      .toBe(true);
    await expect
      .poll(() =>
        posted.some((p) => p.key === "QUEUE_WAIT" && p.value === "15s"),
      )
      .toBe(true);
    await page.route("**/admin/api/settings", async (route) => {
      if (route.request().method() !== "GET") {
        await route.fallback();
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          settings: [
            { key: "SLOTS_PER_ACCOUNT", value: "3", source: "db" },
            { key: "QUEUE_WAIT", value: "1m0s", source: "db" },
            { key: "QUEUE_DEPTH", value: "16", source: "db" },
            { key: "MAX_SPILL_ACCOUNTS", value: "0", source: "db" },
          ],
          degraded: false,
        }),
      });
    });
    await page.reload();
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
  });

  test("Pool strategy badge reads the loader defaults for blank queue rows", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    // Blank / whitespace overlay rows are what the gateway loader is
    // zero-tolerant about: QUEUE_WAIT falls back to 30s and QUEUE_DEPTH to
    // 16 (backend/internal/config/config_load.go), so a stock install
    // still reads Balance — never Custom.
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, {
      seed: [
        { key: "QUEUE_WAIT", value: "   ", source: "db" },
        { key: "QUEUE_DEPTH", value: "", source: "db" },
      ],
    });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(page.getByTestId("strategy-rows")).toBeVisible();
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
    await expect(
      page.getByRole("button", { name: "Reset to Balance" }),
    ).toHaveCount(0);
  });

  test("Pool strategy badge reads the loader defaults for unparseable queue rows", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    // Neither "not-a-duration" (QUEUE_WAIT) nor "lots" (QUEUE_DEPTH) is a
    // value the loader would keep, so the badge reports the defaults it
    // would run with instead of falling to Custom.
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, {
      seed: [
        { key: "QUEUE_WAIT", value: "not-a-duration", source: "db" },
        { key: "QUEUE_DEPTH", value: "lots", source: "db" },
      ],
    });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radio", { name: "Balance", exact: true }),
    ).toHaveAttribute("aria-checked", "true");
  });

  test("the four strategy keys have exactly one editor each, in the strategy card", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    const rows = page.getByTestId("strategy-rows");
    await expect(rows).toBeVisible();
    // One editor per owned key, anywhere on the Controls tab...
    await expect(page.locator('input[aria-label="QUEUE_WAIT"]')).toHaveCount(1);
    await expect(page.locator('input[aria-label="QUEUE_DEPTH"]')).toHaveCount(
      1,
    );
    await expect(
      page.locator('input[aria-label="SLOTS_PER_ACCOUNT"]'),
    ).toHaveCount(1);
    await expect(
      page.locator('input[aria-label="MAX_SPILL_ACCOUNTS"]'),
    ).toHaveCount(1);
    // ...and that editor is the strategy card's own row.
    await expect(rows.locator('input[aria-label="QUEUE_WAIT"]')).toHaveCount(1);
    await expect(rows.locator('input[aria-label="QUEUE_DEPTH"]')).toHaveCount(
      1,
    );
    await expect(
      rows.locator('input[aria-label="SLOTS_PER_ACCOUNT"]'),
    ).toHaveCount(1);
    await expect(
      rows.locator('input[aria-label="MAX_SPILL_ACCOUNTS"]'),
    ).toHaveCount(1);
    // No catalog key has a second editor anywhere on the tab either: every
    // row renders its key as one <code> chip, so a duplicate chip is a
    // duplicate owner.
    const meta = f.configMeta;
    if (!Array.isArray(meta))
      throw new Error("config-meta fixture is not an array");
    const keys = meta.flatMap((e) =>
      e && typeof e === "object" && "key" in e ? [String(e.key)] : [],
    );
    const dupes = await page.evaluate((ks) => {
      const chips = Array.from(document.querySelectorAll("code")).map((c) =>
        (c.textContent ?? "").trim(),
      );
      return ks.filter((k) => chips.filter((t) => t === k).length > 1);
    }, keys);
    expect(dupes).toEqual([]);
  });

  test("Pool header queue posture agrees with the strategy card badge", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    // Prod shape: the queue posture is Balance (QUEUE_WAIT=60s /
    // QUEUE_DEPTH=16, MAX_SPILL_ACCOUNTS=0) at the shipped slot cap.
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, {
      seed: [
        { key: "QUEUE_WAIT", value: "60s", source: "db" },
        { key: "QUEUE_DEPTH", value: "16", source: "db" },
        { key: "SLOTS_PER_ACCOUNT", value: "3", source: "db" },
        { key: "MAX_SPILL_ACCOUNTS", value: "0", source: "db" },
      ],
    });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    const queueChip = page.getByTestId("queue-chip").locator("dd");
    // The queue chip reports the posture from the same source as the card
    // badge (the tokens snapshot carries no posture field).
    await expect(queueChip).toHaveText("Balance");
    await page.getByRole("button", { name: "Strategy" }).click();
    const balance = page.getByRole("radio", { name: "Balance", exact: true });
    const drain = page.getByRole("radio", { name: "Drain", exact: true });
    await expect(balance).toHaveAttribute("aria-checked", "true");
    // One tap on the card moves both surfaces together: same source.
    await drain.click();
    await expect(drain).toHaveAttribute("aria-checked", "true");
    await expect(queueChip).toHaveText("Drain");
    await balance.click();
    await expect(balance).toHaveAttribute("aria-checked", "true");
    await expect(queueChip).toHaveText("Balance");
  });

  test("Pool header queue posture stays unclassified while the store is offline", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    // With the overlay unreachable we cannot know whether saved rows move
    // the strategy keys, so the chip must stay unclassified instead
    // of guessing a posture from file/default values.
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, { degraded: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await expect(page.getByTestId("queue-chip").locator("dd")).toHaveText("—");
  });

  test("the strategy card shows the honest pool ceiling (cap × accounts)", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    // SLOTS_PER_ACCOUNT ships at 3 and
    // the tokens snapshot reports the pooled account count.
    const snapshot = f.tokens;
    const accounts = Number(
      snapshot && typeof snapshot === "object" && "token_count" in snapshot
        ? snapshot.token_count
        : 0,
    );
    expect(accounts).toBeGreaterThan(0);
    await expect(page.getByTestId("pool-ceiling")).toContainText(
      `3 per account × ${accounts} accounts = ${3 * accounts} concurrent turns`,
    );
  });

  test("the pool ceiling line reports an unlimited cap honestly", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, {
      seed: [{ key: "SLOTS_PER_ACCOUNT", value: "0", source: "db" }],
    });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await metaResp;
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(page.getByTestId("pool-ceiling")).toContainText(
      "unlimited per account",
    );
  });

  test("Usage Controls tab renders upstream and quota keys", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await metaResp;
    await page.getByRole("button", { name: "Routing" }).click();
    // Upstream/quota-group keys moved from Settings Advanced to Usage.
    await expect(page.getByText("Upstream & Quota")).toBeVisible();
    await expect(
      page.getByText("REGISTRY_REFRESH", { exact: true }).first(),
    ).toBeVisible();
    await expect(
      page.getByText("MODELS_HIDE_UNAVAILABLE", { exact: true }).first(),
    ).toBeVisible();
  });

  test("Settings hosts the logging keys: LOG_LEVEL plus diagnostics", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    // The log keys are homed on Settings: the working LOG_LEVEL control plus
    // the diagnostics card whose rows the Logs tab's card used to render.
    await expect(
      page.getByRole("heading", { name: "Server Log Level" }),
    ).toBeVisible();
    await expect(page.locator('select[aria-label="LOG_LEVEL"]')).toBeVisible();
    await expect(page.getByText("Logging & Diagnostics")).toBeVisible();
    for (const key of [
      "DEBUG_DUMP",
      "DEVTOOLS_ENABLED",
      "LOG_ACCESS",
      "LOG_FORMAT",
    ]) {
      await expect(page.getByText(key, { exact: true }).first()).toBeVisible();
    }
    // The Logs → Logging destination no longer exists, so no copy on
    // Settings may point at it.
    await expect(
      page.getByRole("link", { name: "Manage log level (Logs → Logging tab)" }),
    ).toHaveCount(0);
    await expect(
      page.getByText(
        "Server log level now lives under the Logs page's Logging tab.",
      ),
    ).toHaveCount(0);
  });

  test("Settings card renders log level and saves", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    // LOG_LEVEL's only functional control is here now: the select instant-
    // saves to the overlay and the row keeps its restart-only honesty.
    const level = page.locator('select[aria-label="LOG_LEVEL"]');
    await level.selectOption("warn");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "LOG_LEVEL" && p.value === "warn"),
      )
      .toBe(true);
    await expect(
      page
        .getByRole("status")
        .filter({ hasText: "LOG_LEVEL saved. It applies after restart." }),
    ).toBeVisible();
    // The old link-out to the Logs page's Logging tab is gone with it.
    await expect(
      page.getByRole("link", { name: "Manage log level (Logs → Logging tab)" }),
    ).toHaveCount(0);
  });

  test("Settings log level saves via the overlay (legacy #config alias routes to Settings)", async ({
    page,
  }) => {
    const f = loadFixtures();
    const configWithContent = {
      ...f.config,
      env_content:
        "LISTEN_ADDR=127.0.0.1:3457\nAUTH_TOKENS=tok0,tok1\nAPI_KEYS=sk-local-xyz\nSAFE_MODE=true\nLOG_LEVEL=info\n",
      has_env_file: true,
      effective: [
        { key: "LISTEN_ADDR", value: "127.0.0.1:3457", secret: false },
        { key: "AUTH_TOKENS", value: "2 token(s)", secret: true },
        { key: "API_KEYS", value: "1 key(s)", secret: true },
        { key: "ADMIN_TOKEN", value: "set", secret: true },
        { key: "SAFE_MODE", value: "true", secret: false },
        { key: "LOG_LEVEL", value: "info", secret: false },
        { key: "COST_MODE", value: "free", secret: false },
        { key: "MAX_MESSAGES_PER_DAY", value: "0", secret: false },
      ],
    };
    await mockDashboard(page, f, { configWithApiKeys: configWithContent });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);

    // Legacy '#config' hash still routes to the Settings page.
    const metaRespLegacy = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#config");
    await metaRespLegacy;
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();

    // LOG_LEVEL is homed on Settings now: the select edits in place, and the
    // old link-out to the Logs page's Logging tab no longer exists.
    await expect(
      page.getByRole("link", { name: "Manage log level (Logs → Logging tab)" }),
    ).toHaveCount(0);
    const logLevel = page.getByRole("combobox", { name: "LOG_LEVEL" });
    await expect(logLevel).toBeVisible();
    await expect(logLevel).toContainText("debug");
    await expect(logLevel).toContainText("trace");
    await logLevel.selectOption("warn");

    // The select instant-saves through the overlay (debounced ~400ms).
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() =>
        posted.some((p) => p.key === "LOG_LEVEL" && p.value === "warn"),
      )
      .toBe(true);
    await expect(
      page
        .getByRole("status")
        .filter({ hasText: "LOG_LEVEL saved. It applies after restart." }),
    ).toBeVisible();
  });

  test("no catalog key renders twice on the Settings page", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    // Every rendered catalog row carries its key as a <code> chip, so a key
    // owned by two cards would show up here as a duplicate chip.
    const meta = f.configMeta;
    if (!Array.isArray(meta))
      throw new Error("config-meta fixture is not an array");
    const keys = meta.flatMap((e) =>
      e && typeof e === "object" && "key" in e ? [String(e.key)] : [],
    );
    expect(keys.length).toBeGreaterThan(0);
    const dupes = await page.evaluate((ks) => {
      const chips = Array.from(document.querySelectorAll("code")).map((c) =>
        (c.textContent ?? "").trim(),
      );
      return ks.filter((k) => chips.filter((t) => t === k).length > 1);
    }, keys);
    expect(dupes).toEqual([]);
    // The search placeholder names the settings this page actually filters,
    // not the whole catalog (most of which is homed on other surfaces).
    const placeholder = await page
      .locator("#settings-search")
      .getAttribute("placeholder");
    const named = Number(/Search (\d+) settings…/.exec(placeholder ?? "")?.[1]);
    // 9 catalog rows the page renders (1 access + 2 general + 1 log level +
    // 4 diagnostics + 1 security), plus the non-catalog admin password row,
    // plus the hidden non-secret catalog keys the "Hidden keys" disclosure
    // lists. Derived from the fixture rather than pinned: the catalog grows
    // on purpose (HTTP_READ_TIMEOUT is the one hidden key another card owns;
    // secrets and SESSION_PROBE_CACHE_TTL never list here), so a literal
    // total only re-breaks on every legitimate catalog addition. What the
    // page must guarantee is that the two edges hold: it names more than
    // nothing, and fewer than the whole catalog.
    const hiddenRows = (
      meta as { key: string; hidden?: boolean; secret?: boolean }[]
    ).filter(
      (e) => e.key && e.hidden && !e.secret && e.key !== "HTTP_READ_TIMEOUT",
    ).length;
    expect(named).toBe(10 + hiddenRows);
    expect(named).toBeLessThan(keys.length);
  });

  test("Settings rejected save keeps the edited value with a Retry affordance", async ({
    page,
  }) => {
    const f = loadFixtures();
    const configWithContent = {
      ...f.config,
      env_content:
        "LISTEN_ADDR=127.0.0.1:3457\nAUTH_TOKENS=tok0,tok1\nAPI_KEYS=sk-local-xyz\nSAFE_MODE=true\nLOG_LEVEL=info\n",
      has_env_file: true,
      effective: [
        { key: "LISTEN_ADDR", value: "127.0.0.1:3457", secret: false },
        { key: "AUTH_TOKENS", value: "2 token(s)", secret: true },
        { key: "API_KEYS", value: "1 key(s)", secret: true },
        { key: "ADMIN_TOKEN", value: "set", secret: true },
        { key: "SAFE_MODE", value: "true", secret: false },
        { key: "LOG_LEVEL", value: "info", secret: false },
        { key: "COST_MODE", value: "free", secret: false },
        { key: "MAX_MESSAGES_PER_DAY", value: "0", secret: false },
      ],
    };
    await mockDashboard(page, f, { configWithApiKeys: configWithContent });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, { postStatus: 400 });

    const metaResp = page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    const safeMode = page.getByRole("switch", { name: "SAFE_MODE" });
    await expect(safeMode).toHaveAttribute("aria-checked", "true");

    // Toggling instant-saves; the 400 rejection surfaces inline on the row.
    await safeMode.click();
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10000 },
    );
    await expect
      .poll(() => posted.filter((p) => p.key === "SAFE_MODE").length)
      .toBeGreaterThan(0);
    await expect(
      page.getByRole("status").filter({ hasText: "Setting rejected: boom" }),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
    // The control keeps the edited value (no revert to server state).
    await expect(safeMode).toHaveAttribute("aria-checked", "false");

    // Retry re-POSTs the same key.
    const before = posted.filter((p) => p.key === "SAFE_MODE").length;
    await page.getByRole("button", { name: "Retry" }).click();
    await expect
      .poll(() => posted.filter((p) => p.key === "SAFE_MODE").length)
      .toBeGreaterThan(before);
  });
});
