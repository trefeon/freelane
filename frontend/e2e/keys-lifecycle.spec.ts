import { test, expect } from "@playwright/test";
import {
  loadFixtures,
  mockDashboard,
  mockSettingsOverlay,
  type PostedSetting,
} from "./mocks.js";
import {
  adminUrl,
  captureConfigPosts,
  configWithKeysEnv,
  discountToken,
  forceLogin401,
  killTokensApi,
  meteredToken,
  mockRefundReplay,
  mockStatefulKeysConfig,
  mockTeamUsage,
  mockUsage,
  refundPendingToken,
  SEED_KEYS,
  settledRefundToken,
  teamKeyRow,
  tokenRow,
  tokensPayload,
} from "./mock-usage.js";

// Keys lifecycle (merged keys-usage-logs + interactables-db): client API
// keys (masked list, generate-once, reveal/delete), auth banners, usage
// meters/refunds, activity tabs, and the DB-first overlay proofs (per-row
// inline receipts, row Retry, toast lifecycle, restart confirm, LOG_LEVEL
// smoke). One key-lifecycle spec: both files pinned the same overlay flow
// with the same sk-fb- seeds. Web-first assertions only, no sleeps, each
// test seeds its own state (DAMP).
//
// Dropped in the merge (exact-behavior dupes, kept twin named first):
// interactables' failed-login / generate-key / key-reveal (kept the
// keys-usage twins), keys-usage LOG_LEVEL round-trip (kept the @smoke
// twin), the Review try-it row (Review page cut from the bundle), and the
// restart confirm test (CommandCenterCard cut from the Settings page;
// the backend restart route is untouched).

const admin = (hash: string) => `http://127.0.0.1:4173/admin/#${hash}`;
// Shared toast-region scope.
const toasts = (page: Parameters<typeof mockDashboard>[0]) =>
  page.getByLabel("Notifications");

test.describe("keys lifecycle (mock backend)", () => {
  test("keys: empty env shows the open-mode note and no masked rows", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { configWithApiKeys: configWithKeysEnv(f, []) },
      { loginPage: true },
    );

    await page.goto(adminUrl("overview"));
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    await expect(
      page.getByText("No client API keys configured."),
    ).toBeVisible();
    await expect(page.getByText(/sk-fb-•/)).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Generate API Key" }),
    ).toBeVisible();
  });

  test("keys: seeded keys render masked, never in the clear", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { configWithApiKeys: configWithKeysEnv(f, SEED_KEYS) },
      { loginPage: true },
    );

    await page.goto(adminUrl("overview"));
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    await expect(page.getByText(/sk-fb-•/).first()).toBeVisible();
    for (const seed of SEED_KEYS) {
      await expect(page.getByText(seed)).toHaveCount(0);
    }
  });

  test("keys: generate posts the overlay save, shows the key once, Done toasts", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);
    const state = await mockStatefulKeysConfig(page, f, [SEED_KEYS[0]]);
    const envPosts: string[] = [];
    await captureConfigPosts(page, envPosts);

    await page.goto(adminUrl("overview"));
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Generate API Key" }).click();

    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Client API Key Generated");
    await expect(dialog).toContainText("Saved to API_KEYS");
    const shown = (await dialog.locator("code").innerText()).trim();
    expect(shown.startsWith("sk-fb-")).toBe(true);
    expect(shown.length).toBeGreaterThan(10);
    // Overlay-first proof: the write went to POST /admin/api/settings with
    // the merged list (seed + fresh key), never to the .env break-glass
    // endpoint.
    await expect.poll(() => posted.length).toBeGreaterThan(0);
    const last = posted[posted.length - 1];
    expect(last.key).toBe("API_KEYS");
    expect(last.value).toContain(SEED_KEYS[0]);
    expect(last.value).toContain(shown);

    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(
      toasts(page)
        .getByRole("status")
        .filter({ hasText: "saved and applied live" }),
    ).toBeVisible();

    // Save→effective-immediately: the served export carries the new key, so
    // a reload lists it with no file round-trip — and the .env endpoint
    // stayed untouched throughout (I4 UI-side).
    await page.reload();
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    expect(state.keys).toContain(shown);
    await expect(page.getByText(/sk-fb-•/)).toHaveCount(2);
    expect(envPosts.length).toBe(0);
  });

  test("keys: failed save surfaces an error toast and no modal", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, { postStatus: 500 });
    const envPosts: string[] = [];
    await captureConfigPosts(page, envPosts);

    await page.goto(adminUrl("overview"));
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Generate API Key" }).click();

    await expect.poll(() => posted.length).toBeGreaterThan(0);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      toasts(page)
        .getByRole("alert")
        .filter({ hasText: "Setting rejected: boom" }),
    ).toBeVisible();
    expect(envPosts.length).toBe(0);
  });

  test("keys: reveal unmasks; delete Cancel is free, Delete posts + toasts", async ({
    page,
    context,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    const { deleted } = await mockSettingsOverlay(page, posted);
    await mockStatefulKeysConfig(page, f, SEED_KEYS);
    const envPosts: string[] = [];
    await captureConfigPosts(page, envPosts);

    await page.goto(adminUrl("overview"));
    await expect(
      page.getByRole("heading", { name: "Client API Keys" }),
    ).toBeVisible();
    const keyRow = page.locator("div.fp-inset", { hasText: "sk-fb-" }).first();
    await expect(keyRow).toBeVisible();

    await keyRow.getByRole("button", { name: "Show API key" }).click();
    await expect(keyRow.getByText(SEED_KEYS[0])).toBeVisible();
    await keyRow.getByRole("button", { name: "Hide API key" }).click();
    await expect(keyRow.getByText(SEED_KEYS[0])).toHaveCount(0);

    // Cancel on the confirm sends nothing: both rows survive, no write.
    context.once("dialog", (d) => d.dismiss());
    await keyRow.getByRole("button", { name: "Delete API key" }).click();
    await expect(page.getByText(/sk-fb-•/)).toHaveCount(2);
    expect(posted.length).toBe(0);
    expect(deleted.length).toBe(0);

    // Confirm drops the first key through the overlay (filtered list POST);
    // the survivor stays masked and the receipt toasts the live apply.
    context.once("dialog", (d) => d.accept());
    await keyRow.getByRole("button", { name: "Delete API key" }).click();
    await expect.poll(() => posted.length).toBeGreaterThan(0);
    const last = posted[posted.length - 1];
    expect(last.key).toBe("API_KEYS");
    expect(last.value).not.toContain(SEED_KEYS[0]);
    expect(last.value).toContain(SEED_KEYS[1]);
    await expect(
      toasts(page)
        .getByRole("status")
        .filter({ hasText: "saved and applied live" }),
    ).toBeVisible();

    // Dropping the last key DELETEs the row (the overlay 400s an empty
    // value); the empty-state note returns and no .env write fired.
    const survivor = page
      .locator("div.fp-inset", { hasText: "sk-fb-" })
      .first();
    await expect(survivor).toBeVisible();
    context.once("dialog", (d) => d.accept());
    await survivor.getByRole("button", { name: "Delete API key" }).click();
    await expect.poll(() => deleted.length).toBeGreaterThan(0);
    expect(deleted[deleted.length - 1]).toBe("API_KEYS");
    await expect(
      page.getByText("No client API keys configured."),
    ).toBeVisible();
    await expect(
      toasts(page)
        .getByRole("status")
        .filter({ hasText: "Saved value removed" }),
    ).toBeVisible();
    expect(envPosts.length).toBe(0);
  });

  test("auth: 401 login stays on the login view with the server error", async ({
    page,
    context,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await forceLogin401(page);

    await page.goto("http://127.0.0.1:4173/admin/login");
    await page.locator("#token").fill("wrong-token");
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(
      toasts(page).getByRole("alert").filter({ hasText: "Invalid admin" }),
    ).toBeVisible();
    expect(page.url()).toContain("/admin/login");
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
    const cookies = await context.cookies("http://127.0.0.1:4173");
    expect(cookies.find((c) => c.name === "fb_admin")).toBeUndefined();
  });

  test("auth: dead API session raises the expired banner; Log in lands on login", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await killTokensApi(page);
    const deadResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 401,
      { timeout: 15_000 },
    );

    await page.goto(adminUrl("tokens"));
    await deadResp;
    await expect(page.getByText("Session expired")).toBeVisible();
    await expect(
      page.getByText(
        "Your session has ended. Sign in again to continue using the dashboard.",
      ),
    ).toBeVisible();
    await page.getByRole("button", { name: "Log in" }).click();
    await expect(page.locator("#token")).toBeVisible();
    expect(page.url()).toContain("/admin/#login");
  });

  test("usage: freebucks empty renders the hint with no legacy session bars", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { tokens: tokensPayload([tokenRow(0), tokenRow(1)]) },
      { loginPage: true },
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(
      page.getByText(
        "No Freebucks data — run a request or Probe all to populate.",
      ),
    ).toHaveCount(2);
    // Legacy session/premium quota bars are gone: no shared-pool bar, no
    // per-model session table, no usage rings, no reset countdowns.
    await expect(page.getByText("Shared pool")).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "Session quota by model" }),
    ).toHaveCount(0);
    await expect(page.getByRole("progressbar")).toHaveCount(0);
    await expect(page.getByText("resets in")).toHaveCount(0);
  });

  test("usage: metered account renders the daily ring and reset strip", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { tokens: tokensPayload([meteredToken(0), tokenRow(1)]) },
      { loginPage: true },
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const header = page.getByTestId("freebucks-header").first();
    await expect(header).toContainText("50 Freebucks spendable");
    await expect(header).toContainText("= 30 daily + 20 wallet");
    await expect(header).not.toContainText("resets in");
    // Daily pool + wallet, each stated once below the headline.
    const row = page.getByTestId("account-row").first();
    await expect(row).toContainText("Used 45 / 75");
    await expect(row).toContainText("30 left");
    await expect(row).toContainText("Wallet 20");
    // Daily usage ring: 45 of 75 spent = 60%.
    const ring = page.getByRole("progressbar", { name: /Daily usage/ });
    await expect(ring).toBeVisible();
    await expect(ring).toHaveAttribute("aria-valuenow", "60");
    // The reset strip is page-level; per-account clock details render separately.
    await expect(page.getByTestId("reset-strip")).toHaveCount(1);
  });

  test("usage: first-tab discount line when offered, absent otherwise", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { tokens: tokensPayload([discountToken(0, true), tokenRow(1)]) },
      { loginPage: true },
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const line = page.getByTestId("first-tab-discount").first();
    await expect(line).toContainText("First-tab discount");
    await expect(line).toContainText("up to 3 Freebucks off one session");
    await expect(line).toContainText("prices shown include it");
    // The account without the vendor block renders no line.
    await expect(page.getByTestId("first-tab-discount")).toHaveCount(1);
  });

  test("usage: in-use copy while another session holds the offer", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { tokens: tokensPayload([discountToken(0, false)]) },
      { loginPage: true },
    );
    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const line = page.getByTestId("first-tab-discount").first();
    await expect(line).toContainText("First-tab discount in use");
    await expect(line).toContainText("parallel sessions pay the regular price");
  });

  test("usage: tier prefix and pending-refund line render once", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      {
        tokens: tokensPayload([refundPendingToken(0), meteredToken(1)]),
      },
      { loginPage: true },
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const row = page.getByTestId("account-row").first();
    await expect(row).toContainText("FULL");
    const header = page.getByTestId("freebucks-header").first();
    await expect(header).toContainText("50 Freebucks spendable");
    // 95 + 2.5 ≠ 50: no decomposition is claimed for figures that diverge.
    await expect(header).not.toContainText("daily +");
    await expect(row).toContainText("Used 5 / 100");
    await expect(row).toContainText("Wallet 3");
    const refund = page.getByTestId("refund-line");
    await expect(refund).toHaveCount(1);
    await expect(refund).toContainText("awaiting final usage");
  });

  test("usage: pending refund replays to a settled line on refresh", async ({
    page,
  }) => {
    const f = loadFixtures();
    const rows = [refundPendingToken(0)];
    const state = tokensPayload(rows);
    await mockDashboard(page, f, { tokens: state }, { loginPage: true });
    await mockRefundReplay(page, state);
    const replayed = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().includes("/admin/tokens/0/refund-refresh"),
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await replayed;
    // Vendor formatFreebucks rounds the 1.5 mock refund to 2.
    await expect(page.getByTestId("refund-settled-line")).toContainText(
      "2 Freebucks returned to your wallet.",
    );
    await expect(page.getByTestId("refund-line")).toHaveCount(0);
  });

  test("usage: settled zero refund renders the zero line", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      { tokens: tokensPayload([settledRefundToken(0, 0)]) },
      { loginPage: true },
    );

    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(page.getByTestId("refund-settled-line").first()).toContainText(
      "0 Freebucks returned to your wallet.",
    );
  });

  test("activity: four tabs on main (Live/Metrics/Team/Traces, no Logging)", async ({
    page,
  }) => {
    // #609 merged the per-client team-usage tab into Activity: the tab set
    // is Live/Metrics/Team/Traces. A count change here means the IA moved
    // again, not that this test is stale.
    await mockUsage(page, { loginPage: true });

    await page.goto(adminUrl("activity"));
    const tabs = page.getByRole("group", { name: "Activity view" });
    await expect(tabs.getByRole("button")).toHaveCount(4);
    await expect(tabs.getByRole("button", { name: "Requests" })).toBeVisible();
    await expect(tabs.getByRole("button", { name: "Metrics" })).toBeVisible();
    await expect(
      tabs.getByRole("button", { name: "Client Keys" }),
    ).toBeVisible();
    await expect(tabs.getByRole("button", { name: "Traces" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Logging" })).toHaveCount(0);
    await expect(page.locator('select[aria-label="LOG_LEVEL"]')).toHaveCount(0);
    await expect(
      page.getByText("Live traffic, metrics, team usage, and traces."),
    ).toBeVisible();
  });

  test("activity: Team tab renders per-key rows, then the empty state", async ({
    page,
  }) => {
    await mockUsage(page, { loginPage: true });
    await mockTeamUsage(page, [
      teamKeyRow(),
      teamKeyRow({
        key_id: "zzzz000011112222",
        requests: 1,
        success_rate: 1,
        total_tokens: 10,
        by_model: {},
        freebucks: 0,
      }),
    ]);

    await page.goto(adminUrl("activity"));
    await page.getByRole("button", { name: "Client Keys" }).click();
    await expect(
      page.getByRole("heading", { name: "Team usage" }),
    ).toBeVisible();
    const teamTable = page.locator("table", {
      has: page.getByRole("columnheader", { name: "Person / key" }),
    });
    // Short-hash labels only: raw API keys never reach the DOM.
    await expect(teamTable.getByText("aaaabbbbccccdddd")).toBeVisible();
    await expect(teamTable.getByText("zzzz000011112222")).toBeVisible();
    await expect(teamTable.getByText("40 Freebucks")).toBeVisible();
    await expect(teamTable.getByText("50.0%")).toBeVisible();
    await expect(teamTable.getByText("test/priced · 165")).toBeVisible();
    // Raw client keys stay out of the panel even as substrings.
    await expect(teamTable.getByText(/sk-fb-/)).toHaveCount(0);

    await mockTeamUsage(page, []);
    await page.getByRole("button", { name: "Refresh all" }).click();
    await expect(page.getByText("No per-client usage yet.")).toBeVisible();
  });

  test("activity: Live console, Metrics KPIs and Traces rows render from mocks", async ({
    page,
  }) => {
    await mockUsage(page, { loginPage: true });

    await page.goto(adminUrl("activity"));
    await expect(page.getByText("1 model request").first()).toBeVisible();

    await page.getByRole("button", { name: "Table" }).click();
    await expect(page.locator("#log-level")).toBeVisible();
    await expect(page.locator("#log-msg")).toBeVisible();
    const levelResp = page.waitForResponse(
      (r) =>
        r.url().includes("/admin/api/logs") &&
        r.url().includes("level=error") &&
        r.status() === 200,
    );
    await page.locator("#log-level").selectOption("error");
    await levelResp;
    await expect(page.getByText("request 2 completed")).toBeVisible();

    await page.getByRole("button", { name: "Metrics" }).click();
    await expect(page.getByText("Requests served")).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Account fleet activity" }),
    ).toBeVisible();

    await page.getByRole("button", { name: "Traces" }).click();
    await expect(page.locator("table tbody tr")).toHaveCount(2);
    const traceTable = page.locator("table");
    await expect(
      traceTable.getByText("deepseek/deepseek-v4-flash"),
    ).toBeVisible();
    await expect(traceTable.getByText("acquire_ms")).toBeVisible();
    await expect(traceTable.getByText("upstream timeout")).toBeVisible();
  });

  test("logs: legacy #config alias routes to Settings and edits the same control", async ({
    page,
  }) => {
    const { posted } = await mockUsage(page, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );

    await page.goto(adminUrl("config"));
    await metaResp;
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Manage log level (Logs → Logging tab)" }),
    ).toHaveCount(0);
    const logLevel = page.getByRole("combobox", { name: "LOG_LEVEL" });
    await expect(logLevel).toBeVisible();
    await logLevel.selectOption("warn");
    await page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10_000 },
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

  test("@smoke overlay save records the POST, stays inline, raises no toast", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);

    await page.goto(admin("tokens"));
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Strategy" }).click();
    const slots = page.locator('input[aria-label="SLOTS_PER_ACCOUNT"]');
    await expect(slots).toBeVisible();

    const saveReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10_000 },
    );
    await slots.fill("4");
    await saveReq;

    // DB-first proof: the exact overlay payload the gateway would persist.
    await expect
      .poll(() => posted.find((p) => p.key === "SLOTS_PER_ACCOUNT")?.value)
      .toBe("4");
    // Per-row saves stay inline by design (HEAD #563 only moved reset
    // outcomes to the global toaster): the row reports
    // saved-and-live and no toast appears.
    const row = page.locator("div.py-4", { has: slots }).first();
    await expect(
      row.locator('span[role="status"]', {
        hasText: "saved and applied live",
      }),
    ).toBeVisible({ timeout: 10_000 });
    await expect(toasts(page).getByRole("status")).toHaveCount(0);
    await expect(toasts(page).getByRole("alert")).toHaveCount(0);
  });

  test("rejected overlay save surfaces a row Retry and no toast", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, { postStatus: 500 });

    await page.goto(admin("tokens"));
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Strategy" }).click();
    const slots = page.locator('input[aria-label="SLOTS_PER_ACCOUNT"]');
    await slots.fill("4");

    await expect
      .poll(() => posted.filter((p) => p.key === "SLOTS_PER_ACCOUNT").length)
      .toBeGreaterThan(0);
    // Row-level error contract: the row keeps the edited value with an
    // inline Retry affordance; a per-row failure never raises a toast
    // (HEAD #563 only toasts reset outcomes).
    const row = page.locator("div.py-4", { has: slots }).first();
    await expect(row.getByRole("button", { name: "Retry" })).toBeVisible();
    await expect(toasts(page).getByRole("alert")).toHaveCount(0);
    await expect(toasts(page).getByRole("status")).toHaveCount(0);
  });

  test("global toast lifecycle: Escape drops newest, Dismiss clears rest", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    // Two forced login failures push two error toasts through the shared
    // login->toast path (HEAD #563): no overlay involvement. Error tone no
    // longer pins them, so the manual drops below win on their own merits.
    await page.unroute("**/admin/login");
    await page.route("**/admin/login", async (route) => {
      if (route.request().method() === "POST") {
        await route.fulfill({
          status: 401,
          contentType: "application/json",
          body: JSON.stringify({ error: "Invalid admin token." }),
        });
      } else {
        await route.continue();
      }
    });
    await page.goto("http://127.0.0.1:4173/admin/login");
    await page.locator("#token").fill("bad-1");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(
      toasts(page).getByRole("alert").filter({ hasText: "Invalid admin" }),
    ).toBeVisible();
    await page.locator("#token").fill("bad-2");
    await page.getByRole("button", { name: "Sign in" }).click();
    const alerts = toasts(page).getByRole("alert");
    await expect(alerts).toHaveCount(2);

    // Host geometry: the stack is pinned to the viewport top and centred
    // horizontally (fixed percentages resolve against the client box, so
    // measure against it) — never a corner badge.
    const host = await toasts(page).evaluate((el) => {
      const r = el.getBoundingClientRect();
      const vw = document.documentElement.clientWidth;
      return { top: r.top, centreGap: Math.abs(r.left + r.width / 2 - vw / 2) };
    });
    expect(host.top, "anchored to the top edge").toBeLessThanOrEqual(1);
    expect(host.centreGap, "horizontally centred").toBeLessThanOrEqual(1);

    // Escape drops the newest only.
    await page.keyboard.press("Escape");
    await expect(alerts).toHaveCount(1);
    // The per-toast Dismiss button clears the remainder.
    await toasts(page)
      .getByRole("button", { name: "Dismiss notification" })
      .first()
      .click();
    await expect(alerts).toHaveCount(0);
    expect(page.url()).toContain("/admin/login");
  });

  test("token probe receipt surfaces as a success toast", async ({
    page,
    context,
  }) => {
    // Probe ships a native-confirm path under webdriver (confirm store):
    // accept it so the POST fires. (interactions.spec uses page.once for
    // the same reason.)
    context.on("dialog", (d) => d.accept());
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokensPayload([tokenRow(0)])),
      });
    });
    await page.unroute("**/admin/api/config");
    await page.route("**/admin/api/config", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          env_content: "AUTH_TOKENS=tok0\nDEVTOOLS_ENABLED=true\n",
          has_env_file: true,
        }),
      });
    });
    const probeReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/0/test"),
      { timeout: 10_000 },
    );
    await page.route("**/admin/tokens/0/test", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, message: "probe done." }),
      });
    });

    await page.goto(admin("tokens"));
    const row = page
      .locator("table tbody tr")
      .filter({ hasText: "Account #1" });
    await row.locator('button[aria-label*="Expand details"]').click();
    const probeBtn = page
      .locator("table")
      .getByRole("button", { name: "Probe" });
    await expect(probeBtn).toBeVisible();
    await probeBtn.click();
    await probeReq;
    // The per-token action receipt path pushes a success toast (HEAD #563).
    await expect(
      toasts(page).getByRole("status").filter({ hasText: "probe done." }),
    ).toBeVisible();
  });

  test("settings search narrows; gibberish empties with Clear", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await mockSettingsOverlay(page, []);

    await page.goto(admin("settings"));
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    const search = page.locator("#settings-search");
    await expect(search).toBeVisible();

    // Security group bool key (Settings renders only that group + stubs).
    await search.fill("DASHBOARD_REQUIRE_LOGIN");
    await expect(
      page.getByRole("switch", { name: "DASHBOARD_REQUIRE_LOGIN" }),
    ).toBeVisible();
    await expect(
      page.locator('input[aria-label="CORS_ALLOWED_ORIGIN"]'),
    ).toHaveCount(0);

    await search.fill("zzz-no-such-key");
    await expect(page.getByText(/No settings match/)).toBeVisible();
    await page.getByRole("button", { name: "Clear search" }).click();
    await expect(page.locator("#settings-search")).toHaveValue("");
    await expect(
      page.getByRole("switch", { name: "DASHBOARD_REQUIRE_LOGIN" }),
    ).toBeVisible();
  });

  test("pool Fleet/Streaks/Strategy tabs switch panels", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await mockSettingsOverlay(page, []);

    await page.goto(admin("tokens"));
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    // Fleet is the default tab.
    await expect(page.getByText("Account #1").first()).toBeVisible();

    await page.getByRole("button", { name: "Streaks" }).click();
    await expect(page.getByLabel("MATURITY_TOUCH_MODEL")).toBeVisible();
    await expect(page.getByRole("button", { name: "Streaks" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(
      page.getByRole("radio", { name: "Drain", exact: true }),
    ).toBeVisible();

    await page.getByRole("button", { name: "Fleet", exact: true }).click();
    await expect(page.getByText("Account #1").first()).toBeVisible();
  });

  test("token row expands the drawer and collapses it again", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    await mockSettingsOverlay(page, []);

    await page.goto(admin("tokens"));
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({
      timeout: 10_000,
    });
    const expand = table.locator(
      'button[aria-label="Expand details for account 1"]',
    );
    await expand.click();
    // Drawer opens: the pinned-model block renders for the expanded token.
    await expect(table.getByText("Pinned model")).toBeVisible();
    // Collapse hides it again (button label flips with aria-expanded).
    await table
      .locator('button[aria-label="Collapse details for account 1"]')
      .click();
    await expect(table.getByText("Pinned model")).toHaveCount(0);
  });

  test("@smoke seeded LOG_LEVEL round-trips POST then reload-from-GET", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted, {
      seed: [{ key: "LOG_LEVEL", value: "debug", source: "db" }],
    });

    // LOG_LEVEL's only live control is the Settings card (the Logs page
    // carries Live/Metrics/Traces only).
    await page.goto(admin("settings"));
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();
    const level = page.locator('select[aria-label="LOG_LEVEL"]');
    await expect(level).toHaveValue("debug");

    const saveReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
      { timeout: 10_000 },
    );
    await level.selectOption("warn");
    await saveReq;
    await expect
      .poll(() => posted.find((p) => p.key === "LOG_LEVEL")?.value)
      .toBe("warn");

    // Reload: the overlay GET reflects the POST, so the select keeps the
    // new value (DB-first persistence, no env involved).
    await page.reload();
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('select[aria-label="LOG_LEVEL"]')).toHaveValue(
      "warn",
    );
  });

  test("@smoke Logs page carries no Logging settings surface", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await page.goto(admin("activity"));
    await expect(
      page.getByRole("heading", { name: "Logs", exact: true }),
    ).toBeVisible();

    // The Logs page is telemetry only: four tabs (Live/Metrics/Team/Traces),
    // no Logging entry.
    const tabs = page.getByRole("group", { name: "Activity view" });
    await expect(tabs.getByRole("button")).toHaveCount(4);
    await expect(tabs.getByRole("button", { name: "Requests" })).toBeVisible();
    await expect(tabs.getByRole("button", { name: "Metrics" })).toBeVisible();
    await expect(
      tabs.getByRole("button", { name: "Client Keys" }),
    ).toBeVisible();
    await expect(tabs.getByRole("button", { name: "Traces" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Logging" })).toHaveCount(0);

    // Neither Logs card came along: the LOG_LEVEL editor lives on Settings,
    // and the general-group "Logging & Diagnostics" card no longer renders
    // here. The page description stays truthful to the remaining tabs.
    await expect(
      page.getByText("Live traffic, metrics, team usage, and traces."),
    ).toBeVisible();
  });
});
