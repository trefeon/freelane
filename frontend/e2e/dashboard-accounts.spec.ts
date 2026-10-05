import { test, expect } from "@playwright/test";
import {
  loadFixtures,
  loadRealworldFixtures,
  mockDashboard,
  mockSettingsOverlay,
  type PostedSetting,
} from "./mocks.js";
import { liveAllowanceToken } from "./mock-usage.js";
import { adminUrl, tokenRow, tokensPayload } from "./mock-data.js";
const flowAdmin = (hash: string) => `http://127.0.0.1:4173/admin/#${hash}`;

test.describe("dashboard accounts (hermetic mocks)", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("Tokens lists pooled tokens and expands details", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    const expandBtn = table
      .locator('button[aria-label*="Expand details"]')
      .first();
    await expect(expandBtn).toBeVisible();
    await expandBtn.click();
    // Without DEVTOOLS_ENABLED the Dev Session toolbar stays hidden; the
    // live session countdown renders in the status cell under the leased
    // badge (the drawer Active Session banner is gone).
    await expect(page.getByText("Dev Session:")).not.toBeVisible();
    await expect(table.getByText("Active Session:")).toHaveCount(0);
    await expect(
      table.locator('[aria-label^="Session time remaining"]').first(),
    ).toBeVisible();

    // With DEVTOOLS_ENABLED=true the toolbar appears (per-token session spawn).
    await page.unroute("**/admin/api/config");
    await page.route("**/admin/api/config", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          env_content:
            "PORT=3457\nAUTH_TOKENS=tok0,tok1\nDEVTOOLS_ENABLED=true\n",
          has_env_file: true,
        }),
      });
    });
    await page.reload();
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(table.getByText("Dev Session:")).toBeVisible();
    // Issue #322: the 10s hot poll hits ?view=live (static fields ride the
    // once-per-mount full fetch).
    await page.waitForResponse(
      (r) =>
        r.url().includes("/admin/api/tokens") &&
        r.url().includes("view=live") &&
        r.status() === 200,
      { timeout: 12000 },
    );
  });

  test("Tokens rows show the streak badge per account", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    // Fixture token 0 carries streak 7; token 1 carries none.
    const first = table.locator("tbody tr").filter({ hasText: "Account #1" });
    await expect(first.getByLabel("Streak 7 days")).toBeVisible();
    await expect(first.getByLabel("Streak 7 days")).toContainText("7d streak");
    const second = table.locator("tbody tr").filter({ hasText: "Account #2" });
    await expect(second.getByLabel("No streak")).toBeVisible();
    // The Freebucks perk sentence is NOT part of the Fleet row: it renders on
    // the Allowances tab (its own test below). Fixture token 0 carries
    // freebucks_daily_bonus 15, so this asserts the removal, not absent data.
    await expect(first.locator('[title*="Streak perk"]')).toHaveCount(0);
    await expect(first.locator('[title*="more days to unlock"]')).toHaveCount(
      0,
    );
  });

  test("Accounts row renders the streak perk line beside the wallet", async ({
    page,
  }) => {
    const f = loadFixtures();
    // The live pair (akmalrzn15): the perk is credited to the WALLET every
    // Pacific day, so it rides the wallet line verbatim and never inflates
    // the server's daily pool.
    const tokens = JSON.parse(JSON.stringify(f.tokens));
    tokens.tokens[0] = liveAllowanceToken(0);
    await mockDashboard(page, f, { tokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const line = page.getByTestId("streak-perk");
    await expect(line).toHaveCount(1);
    await expect(line).toContainText("Wallet 25");
    await expect(line).toContainText(
      "🎁 Streak perk: +15 Freebucks every Pacific day",
    );
    const header = page.getByTestId("freebucks-header").first();
    await expect(header).toContainText("40 Freebucks spendable");
    await expect(header).toContainText("= 15 daily + 25 wallet");
    // The daily pool is the server's own 25, never 25 + the 15 bonus.
    await expect(page.getByTestId("account-row").first()).toContainText(
      "Used 10 / 25",
    );
  });

  test("Tokens active rows carry Drop Session in the Instance cell; idle rows carry none", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    // No expansion: fixture token 0 is leased, so its Instance cell stacks
    // the Drop Session kill switch under the session_model badge, while the
    // Status cell keeps only the countdown timer + LEASED badge.
    // Cells: 0 expand/drag, 1 account, 2 status, 3 instance.
    const active = table.locator("tbody tr").filter({ hasText: "Account #1" });
    await expect(
      active.locator("td").nth(3).getByRole("button", { name: "Drop Session" }),
    ).toBeVisible();
    await expect(
      active.locator("td").nth(2).getByRole("button", { name: "Drop Session" }),
    ).toHaveCount(0);
    // Fixture token 2 is idle with no remaining session: no kill switch.
    const idle = table.locator("tbody tr").filter({ hasText: "Account #3" });
    await expect(
      idle.getByRole("button", { name: "Drop Session" }),
    ).toHaveCount(0);
  });

  test("Tokens drawer shows pinned models for locked slots", async ({
    page,
  }) => {
    const f = loadFixtures();
    const lockedTokens = JSON.parse(JSON.stringify(f.tokens));
    lockedTokens.tokens[0].pinned_model = "z-ai/glm-5.2";
    lockedTokens.tokens[0].pin_skips = 3;
    await mockDashboard(page, f, { tokens: lockedTokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(page.getByText("Pinned model").first()).toBeVisible();
    await expect(page.getByText("z-ai/glm-5.2").first()).toBeVisible();
    await expect(
      page.getByText("3 request(s) routed elsewhere by this pin").first(),
    ).toBeVisible();
  });

  test("Token drawer pins a model through PIN_MODEL save", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    const posted: PostedSetting[] = [];
    await mockSettingsOverlay(page, posted);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(
      page.getByText("Unlocked — serves any model.").first(),
    ).toBeVisible();

    await table
      .getByLabel("Pin a model to this token")
      .selectOption("mimo/mimo-v2.5");
    await Promise.all([
      page.waitForRequest(
        (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
        { timeout: 10000 },
      ),
      table.getByRole("button", { name: "Pin" }).click(),
    ]);
    // Stable identity: the drawer posts the account key (email fallback in
    // fixtures), never the roster position.
    await expect
      .poll(() => posted.find((p) => p.key === "PIN_MODEL")?.value ?? "")
      .toContain("dev@example.com:mimo/mimo-v2.5");
  });

  test("Token drawer clears a pin through PIN_MODEL delete", async ({
    page,
  }) => {
    const f = loadFixtures();
    const pinnedTokens = JSON.parse(JSON.stringify(f.tokens));
    pinnedTokens.tokens[0].pinned_model = "mimo/mimo-v2.5";
    await mockDashboard(page, f, { tokens: pinnedTokens });
    const posted: PostedSetting[] = [];
    const { deleted } = await mockSettingsOverlay(page, posted);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const table = page.locator("table.fp-table");
    await expect(table.getByText("Account #1")).toBeVisible({ timeout: 10000 });
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(page.getByText("mimo/mimo-v2.5").first()).toBeVisible();
    // Clearing the last pin DELETEs the overlay row (never POSTs empty):
    // the gateway 400s an empty PIN_MODEL write ("use DELETE to reset").
    await Promise.all([
      page.waitForRequest(
        (r) =>
          r.method() === "DELETE" &&
          r.url().includes("/admin/api/settings/PIN_MODEL"),
        { timeout: 10000 },
      ),
      table.getByRole("button", { name: "Clear pin" }).click(),
    ]);
    await expect.poll(() => deleted, { timeout: 10000 }).toEqual(["PIN_MODEL"]);
    expect(posted.filter((p) => p.key === "PIN_MODEL")).toEqual([]);
  });

  test("Quota Tracker shows Freebucks empty state, no session quota bars", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    let tokensCount = 0;
    page.on("response", (res) => {
      if (res.url().includes("/admin/api/tokens")) tokensCount++;
    });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    // Sidebar entry links to the merged page
    await expect(page.getByRole("link", { name: "Accounts" })).toBeVisible();
    // Per-account cards: one per pooled account (1-based Account # labels)
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Account #5" }),
    ).toBeVisible();
    // (dead-mode absence pins removed in the purge: Shared pool /
    // 4-day / Reset-Aug-30 modes are gone; the live Freebucks contract
    // below is the guard)
    // Tokens without Freebucks or premium data show the empty-state hint
    await expect(
      page
        .getByText(
          "No Freebucks data — run a request or Probe all to populate.",
        )
        .first(),
    ).toBeVisible();

    // Legacy per-model session quota tables are gone: no heading, no
    // usage bars, no reset countdowns from quota rows.
    await expect(
      page.getByRole("heading", { name: "Session quota by model" }),
    ).toHaveCount(0);
    await expect(page.locator('table [role="progressbar"]')).toHaveCount(0);

    // Polls every 10s: a second tokens fetch proves periodic refresh
    await page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
      { timeout: 12000 },
    );
    expect(tokensCount).toBeGreaterThanOrEqual(2);
  });

  test("Accounts reset strip carries the shared countdown", async ({
    page,
  }) => {
    const f = loadFixtures();
    // Metered account (issue #364): the row states its own spendable total,
    // daily pool and wallet once each; the all-accounts "resets in" countdown
    // stays in the global strip.
    const meteredTokens = JSON.parse(JSON.stringify(f.tokens));
    meteredTokens.tokens[0].freebucks = {
      balance: 50,
      daily: {
        remaining: 30,
        limit: 75,
        reset_at: "2030-01-01T00:00:00Z",
        reset_at_utc: "2030-01-01T00:00:00Z",
      },
      wallet: { balance: 20 },
      monthly: { remaining: 20 },
      prices: {},
    };
    await mockDashboard(page, f, { tokens: meteredTokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const header = page.getByTestId("freebucks-header").first();
    // One figure per fact: the headline states the spendable total and, when
    // the served figures add up, its own decomposition; the daily pool and
    // the wallet below carry the rest exactly once.
    await expect(header).toContainText("50 Freebucks spendable");
    await expect(header).toContainText("= 30 daily + 20 wallet");
    await expect(header).not.toContainText("30/75");
    await expect(header).not.toContainText("resets in");
    const row = page.getByTestId("account-row").first();
    await expect(row).toContainText("Used 45 / 75");
    await expect(row).toContainText("30 left");
    await expect(row).toContainText("Wallet 20");
    await expect(row).not.toContainText("Resets in");
    await expect(page.getByTestId("reset-strip")).toHaveCount(1);
    await expect(page.getByTestId("reset-strip")).toContainText("resets in");
  });

  test("Accounts row renders the first-tab discount line when offered", async ({
    page,
  }) => {
    const f = loadFixtures();
    // Vendor 6cd8970 first-tab offer: an available offer renders the
    // discount line with the amount; accounts without the block render
    // no line.
    const discountTokens = JSON.parse(JSON.stringify(f.tokens));
    discountTokens.tokens[0].freebucks = {
      balance: 50,
      daily: {
        remaining: 30,
        limit: 75,
        reset_at: "2030-01-01T00:00:00Z",
        reset_time_zone: "America/New_York",
      },
      wallet: { balance: 20 },
      prices: {},
      first_tab_discount: { amount: 3, available: true },
    };
    await mockDashboard(page, f, { tokens: discountTokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const line = page.getByTestId("first-tab-discount").first();
    await expect(line).toContainText("First-tab discount");
    await expect(line).toContainText("up to 3 Freebucks off one session");
    await expect(line).toContainText("prices shown include it");
  });

  test("Accounts row renders the in-use copy while another session holds the offer", async ({
    page,
  }) => {
    const f = loadFixtures();
    const heldTokens = JSON.parse(JSON.stringify(f.tokens));
    heldTokens.tokens[0].freebucks = {
      balance: 50,
      daily: { remaining: 30, limit: 75, reset_at: "2030-01-01T00:00:00Z" },
      wallet: { balance: 20 },
      prices: {},
      first_tab_discount: {
        amount: 3,
        available: false,
        holder_surface: "desktop",
      },
    };
    await mockDashboard(page, f, { tokens: heldTokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const line = page.getByTestId("first-tab-discount").first();
    await expect(line).toContainText("First-tab discount in use");
    await expect(line).toContainText("parallel sessions pay the regular price");
  });

  test("Accounts row renders the tier prefix and pending-refund line", async ({
    page,
  }) => {
    const f = loadFixtures();
    // Full-tier account with a parked release: the identity row carries the
    // server-driven tier badge, the parked release renders once, and a
    // payload whose wallet does NOT add up to the served spendable total
    // claims no decomposition.
    const refundTokens = JSON.parse(JSON.stringify(f.tokens));
    refundTokens.tokens[0].access_tier = "full";
    refundTokens.tokens[0].freebucks = {
      balance: 50,
      daily: { remaining: 95, limit: 100, reset_at: "2030-01-01T00:00:00Z" },
      wallet: { balance: 2.5 },
      prices: {},
    };
    refundTokens.tokens[0].pending_refund = "inst-abc-123";
    await mockDashboard(page, f, { tokens: refundTokens });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    const row = page.getByTestId("account-row").first();
    await expect(row).toContainText("FULL");
    const header = page.getByTestId("freebucks-header").first();
    await expect(header).toContainText("50 Freebucks spendable");
    // 95 + 2.5 ≠ 50: the card states the total and invents no bucket.
    await expect(header).not.toContainText("daily +");
    await expect(row).toContainText("Used 5 / 100");
    await expect(row).toContainText("Wallet 3");
    const refund = page.getByTestId("refund-line");
    await expect(refund).toHaveCount(1);
    await expect(refund).toContainText("awaiting final usage");
  });

  test("Accounts pending refund replays to a settled line on refresh", async ({
    page,
  }) => {
    const f = loadFixtures();
    const state = JSON.parse(JSON.stringify(f.tokens));
    state.tokens[0].pending_refund = "inst-abc-123";
    delete state.tokens[0].last_refund;
    await mockDashboard(page, f, { tokens: state });
    // Mutable tokens payload: the refund-refresh replay settles the parked
    // release, and the next tokens fetch carries the receipt.
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(state),
      });
    });
    await page.route("**/admin/tokens/0/refund-refresh", async (route) => {
      delete state.tokens[0].pending_refund;
      state.tokens[0].last_refund = 1.5;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          ok: true,
          message: "Token 0 refund settled: 1.5 Freebucks returned to wallet.",
        }),
      });
    });
    const replayed = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().includes("/admin/tokens/0/refund-refresh"),
    );
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    // The pending line fires one automatic refresh on first render (pinned
    // by the sibling test); the mock settles fast, so assert the replay
    // POST plus the settled line replacing the pending one.
    await replayed;
    // Vendor formatFreebucks rounds the 1.5 mock refund to 2.
    await expect(page.getByTestId("refund-settled-line")).toContainText(
      "2 Freebucks returned to your wallet.",
    );
    await expect(page.getByTestId("refund-line")).toHaveCount(0);
  });

  test("Accounts settled zero refund renders the zero line", async ({
    page,
  }) => {
    const f = loadFixtures();
    // A zero receipt is settled, not unknown: last_refund 0 renders.
    const zeroTokens = JSON.parse(JSON.stringify(f.tokens));
    zeroTokens.tokens[0].last_refund = 0;
    await mockDashboard(page, f, { tokens: zeroTokens });
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(page.getByTestId("refund-settled-line").first()).toContainText(
      "0 Freebucks returned to your wallet.",
    );
  });

  test("tokens: add-token invalid format errors client-side and never POSTs", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    let addPosts = 0;
    page.on("request", (req) => {
      if (req.method() === "POST" && req.url().includes("/admin/tokens/add"))
        addPosts++;
    });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();

    const input = page.locator("#add-token-input");
    await input.fill("short");
    // Client-side validation error + disabled submit (no server round trip possible).
    await expect(
      page.getByText(
        "Token must be at least 10 characters and must not contain spaces, commas, or Bearer prefix",
      ),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add Token" }),
    ).toBeDisabled();

    // Enter in the form reaches the submit guard too — still no POST.
    await input.press("Enter");
    await expect(page.locator("#add-token-input")).toHaveValue("short");
    expect(addPosts).toBe(0);
  });

  test("tokens: add-token valid format POSTs the token value and shows success", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    let postedBody = "";
    await page.route("**/admin/tokens/add", async (route) => {
      postedBody = route.request().postData() || "";
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          ok: true,
          message: "Token added to pool and saved to .env.",
        }),
      });
    });
    // Real-world UUID / session token format.
    const validToken = "550e8400-e29b-41d4-a716-446655440000";

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();

    const input = page.locator("#add-token-input");
    await input.fill(validToken);
    await expect(page.getByText("Valid format")).toBeVisible();

    const addReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/add"),
    );
    await page.getByRole("button", { name: "Add Token" }).click();
    await addReq;

    // The exact token value traveled as JSON {token: ...}.
    expect(JSON.parse(postedBody)).toEqual({ token: validToken });
    // Success alert renders and the form is cleared.
    const success = page.getByText("Token added to pool and saved to .env.");
    await expect(success).toBeVisible();
    await expect(input).toHaveValue("");
    // Alert auto-dismisses: still up mid-window, gone after the 10s fade.
    await expect(success).toBeVisible({ timeout: 5000 });
    await expect(success).toBeHidden({ timeout: 15000 });
  });

  test("tokens: remove of a middle row posts its own index and keeps the last token (regression)", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    const state = { tokens: [tokenRow(0), tokenRow(1), tokenRow(2)] };
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokensPayload(state.tokens)),
      });
    });

    let removeBody = "";
    await page.route("**/admin/tokens/remove", async (route) => {
      removeBody = route.request().postData() || "";
      const idx = JSON.parse(removeBody || "{}").token as number;
      state.tokens = state.tokens.filter((t) => t.index !== idx);
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          ok: true,
          message: `Token ${idx} removed from the pool and .env.`,
        }),
      });
    });

    // Waits before the trigger: the refetch after removal races nothing.
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(page.locator("table tbody tr")).toHaveCount(3);
    await expect(
      page.locator("table tbody tr").filter({ hasText: "Account #2" }),
    ).toBeVisible();

    const removeReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/remove"),
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    const rowToRemove = page
      .locator("table tbody tr")
      .filter({ hasText: "Account #2" });
    page.once("dialog", (d) => d.accept());
    await rowToRemove
      .getByRole("button", { name: "Remove", exact: true })
      .click();
    const req = await removeReq;

    // Row index 1 (the middle row — NOT the last) travels as token=1.
    expect(JSON.parse(req.postData() || "{}")).toEqual({ token: 1 });
    await refetch;
    await expect(
      page.getByText("Token 1 removed from the pool and .env."),
    ).toBeVisible();
    await expect(page.locator("table tbody tr")).toHaveCount(2);
    // The middle row is gone; the previously-last token (index 2) remains.
    await expect(
      page.locator("table tbody tr").filter({ hasText: "Account #2" }),
    ).toHaveCount(0);
    await expect(
      page.locator("table tbody tr").filter({ hasText: "Account #3" }),
    ).toBeVisible();
  });

  test("tokens: lock and unlock post per-action endpoints and flip the row state", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    const state = { tokens: [tokenRow(0), tokenRow(1)] };
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokensPayload(state.tokens)),
      });
    });
    await page.route("**/admin/tokens/0/lock", async (route) => {
      state.tokens[0].locked = true;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, message: "Token 0 locked" }),
      });
    });
    await page.route("**/admin/tokens/0/unlock-lock", async (route) => {
      state.tokens[0].locked = false;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, message: "Token 0 unlocked" }),
      });
    });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const row0 = page
      .locator("table tbody tr")
      .filter({ hasText: "Account #1" });
    await expect(page.locator("table tbody tr")).toHaveCount(2);
    await expect(row0.getByRole("button", { name: "Lock" })).toBeVisible();

    // Lock: POST /admin/tokens/0/lock with an empty JSON body.
    const lockReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/0/lock"),
    );
    const lockedRefetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await row0.getByRole("button", { name: "Lock" }).click();
    const lock = await lockReq;
    expect(lock.postData()).toBe("{}");
    await lockedRefetch;

    // Row reflects the locked state: status badge + Unlock action.
    await expect(row0.getByRole("button", { name: "Unlock" })).toBeVisible();
    await expect(row0.getByText("locked")).toBeVisible();

    // Unlock: POST /admin/tokens/0/unlock-lock (its own endpoint, not /lock).
    const unlockReq = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().includes("/admin/tokens/0/unlock-lock"),
    );
    const unlockedRefetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await row0.getByRole("button", { name: "Unlock" }).click();
    const unlock = await unlockReq;
    expect(unlock.postData()).toBe("{}");
    await unlockedRefetch;

    await expect(row0.getByRole("button", { name: "Lock" })).toBeVisible();
    await expect(row0.getByText("locked")).toHaveCount(0);
  });

  test("tokens: device login starts the wizard, surfaces the login URL and copy button", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    const loginUrl = "https://freebuff.app/device/login?code=fp-demo-0001";
    await page.route("**/admin/login/start", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          fingerprint: "fp-demo-0001",
          login_url: loginUrl,
        }),
      });
    });
    // Device wizard stays pending so the alert remains stable for assertions.
    await page.route("**/admin/login/status**", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ status: "pending" }),
      });
    });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();

    const startReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/login/start"),
    );
    await page.getByRole("button", { name: "Device Login" }).click();
    await startReq;

    // Status alert shows the URL, an Open link and the copy button.
    await expect(
      page.getByText("Open this URL in your browser to sign in:"),
    ).toBeVisible();
    await expect(page.getByText(loginUrl, { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Copy link" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Open" })).toHaveAttribute(
      "href",
      loginUrl,
    );
  });

  test("quota: pooled tokens without quota data render the no-premium placeholder", async ({
    page,
  }) => {
    const f = loadFixtures();
    // Two pooled tokens, neither carrying premium_quota (or session quota).
    await mockDashboard(
      page,
      f,
      {
        tokens: tokensPayload([
          tokenRow(0, { has_quota: true, quota: [] }),
          tokenRow(1, { has_quota: true, quota: [] }),
        ]),
      },
      { loginPage: true },
    );

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();

    // Accounts are pooled, so per-account cards render (not the empty pool state).
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Account #2" }),
    ).toBeVisible();
    await expect(page.getByText("No tokens in pool")).toHaveCount(0);

    // No Freebucks or premium data yet: the per-token hint renders for
    // every pooled token, and no legacy session-quota section exists.
    await expect(
      page.getByText(
        "No Freebucks data — run a request or Probe all to populate.",
      ),
    ).toHaveCount(2);
    await expect(
      page.getByRole("heading", { name: "Session quota by model" }),
    ).toHaveCount(0);
    // The accounting revamp notice is gone from this page (no per-card
    // explainers; the served-models list lives once on the Models tab).
    await expect(page.getByText("Meet Freebucks")).toHaveCount(0);
    await expect(page.getByTestId("account-row")).toHaveCount(2);
  });

  test("quota: account rows survive the live hot poll", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      {
        tokens: tokensPayload([tokenRow(0, { has_quota: true, quota: [] })]),
      },
      { loginPage: true },
    );
    // Live-shape override (registered after mockDashboard so it wins for the
    // hot-poll URL): the true live card carries session/quota rows — and
    // nothing account-stable.
    await page.route("**/admin/api/tokens?view=live", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          token_count: 1,
          has_tokens: true,
          tokens: [
            {
              index: 0,
              session_status: "idle",
              active_runs: 0,
              requests: 0,
              messages_24h: 0,
              session_instance: "",
              session_model: "",
              session_remaining_seconds: 0,
              quota: [],
              has_quota: false,
            },
          ],
        }),
      });
    });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    // Wait for the 10s hot poll to land, then prove the row persists.
    await page.waitForResponse(
      (r) =>
        r.url().includes("/admin/api/tokens") &&
        r.url().includes("view=live") &&
        r.status() === 200,
      { timeout: 15000 },
    );
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(
      page.getByText(
        "No Freebucks data — run a request or Probe all to populate.",
      ),
    ).toBeVisible();
  });

  test("tokens: row drag and drop triggers move action", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Pool Tokens" }),
    ).toBeVisible();

    // No standalone grip handle: the whole row is the drag handle, with
    // Move Up / Move Down buttons as the explicit reorder path.
    await expect(page.getByLabel("Drag to reorder")).toHaveCount(0);

    // Verify move action POST payload on drop / move
    let swapPayload: Record<string, any> | null = null;
    await page.route(/\/admin\/tokens\/swap$/, async (route) => {
      swapPayload = JSON.parse(route.request().postData() || "{}");
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, message: "Token moved successfully" }),
      });
    });

    const rows = page.locator("tbody tr");
    await expect(rows.first()).toHaveAttribute("draggable", "true");

    // Perform drag and drop from row 0 to row 1
    await rows.first().dragTo(rows.nth(1));

    expect(swapPayload).not.toBeNull();
    expect(swapPayload?.from).toBe(0);
    expect(swapPayload?.to).toBe(1);
    expect(swapPayload?.action).toBe("move");
  });

  test("quota: reset strip renders the shared pacific-midnight countdown", async ({
    page,
  }) => {
    // Fresh reset dates: the archived Sept-6 reset_at is stale, which the
    // vendor refill-pending rule renders as "Updating balance…" instead.
    const f = loadRealworldFixtures();
    const list = f.tokens.tokens ?? f.tokens;
    for (const t of Array.isArray(list) ? list : []) {
      if (t.freebucks?.daily) {
        t.freebucks.daily.reset_at = "2030-01-01T07:00:00Z";
        t.freebucks.daily.reset_at_utc = "2030-01-01T07:00:00Z";
      }
    }
    await mockDashboard(page, f);
    await page.goto(flowAdmin("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await page.getByText("Account #1").first().waitFor();
    // One strip for the whole page (first account reset time, shared
    // countdown) — no per-row Refresh buttons remain here. One page-level
    // Probe all button (POST /admin/tokens/test-all, zero-cost) serves the
    // whole list instead.
    await expect(page.getByTestId("reset-strip")).toHaveCount(1);
    await expect(page.getByTestId("reset-strip")).toContainText("resets in");
    await expect(page.getByTestId("account-row").first()).not.toContainText(
      "Resets in",
    );
    await expect(page.getByRole("button", { name: "Refresh" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Probe all" })).toBeVisible();
  });

  test("quota: exempt account shows quota exempt chip", async ({ page }) => {
    const f = loadRealworldFixtures();
    const tokens = JSON.parse(JSON.stringify(f.tokens));
    const list = tokens.tokens ?? tokens;
    const withFb = (Array.isArray(list) ? list : []).find((t) => t.freebucks);
    if (!withFb) throw new Error("RW tokens fixture has no freebucks row");
    withFb.freebucks.quota_exempt = true;
    await mockDashboard(page, f);
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokens),
      });
    });
    await page.goto(flowAdmin("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(page.getByText("quota exempt").first()).toBeVisible();
  });

  test("tokens: paywalled model disables spawn", async ({ page }) => {
    const f = loadRealworldFixtures();
    const tokens = JSON.parse(JSON.stringify(f.tokens));
    const list = tokens.tokens ?? tokens;
    const metered = (Array.isArray(list) ? list : []).find((t) => t.freebucks);
    if (!metered) throw new Error("RW tokens fixture has no freebucks row");
    metered.freebucks.balance = 1;
    metered.freebucks.prices = { "deepseek/deepseek-v4-flash": 9999 };
    await mockDashboard(page, f);
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokens),
      });
    });
    await page.unroute("**/admin/api/config");
    await page.route("**/admin/api/config", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          env_content: "PORT=3457\nAUTH_TOKENS=tok0\nDEVTOOLS_ENABLED=true\n",
          has_env_file: true,
        }),
      });
    });
    await page.goto(flowAdmin("tokens"));
    const table = page.locator("table.fp-table");
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(table.getByText("Dev Session:")).toBeVisible();
    const picker = table.locator("select").first();
    await expect(
      picker.locator('option[value="deepseek/deepseek-v4-flash"]'),
    ).toBeDisabled();
    await picker.evaluate((el, v) => {
      (el as HTMLSelectElement).value = v;
      el.dispatchEvent(new Event("change", { bubbles: true }));
    }, "deepseek/deepseek-v4-flash");
    await expect(table.getByText(/Not enough Freebucks/).first()).toBeVisible();
    await expect(
      table.getByRole("button", { name: "Make Session" }),
    ).toBeDisabled();
  });

  test("tokens: spawn picker lists only served models", async ({ page }) => {
    // The 18-row catalog lists withdrawn, retired and tier-only rows the
    // gateway never serves; the spawn picker must offer exactly the served
    // set (vendor a2fd480 retired Muse Spark 1.2 from every picker).
    await mockDashboard(page, loadFixtures());
    await page.goto(flowAdmin("tokens"));
    // The per-token Dev Session toolbar renders with DEVTOOLS_ENABLED=true.
    await page.unroute("**/admin/api/config");
    await page.route("**/admin/api/config", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          env_content: "PORT=3457\nAUTH_TOKENS=tok0\nDEVTOOLS_ENABLED=true\n",
          has_env_file: true,
        }),
      });
    });
    await page.reload();
    const table = page.locator("table.fp-table");
    await table.locator('button[aria-label*="Expand details"]').first().click();
    await expect(table.getByText("Dev Session:")).toBeVisible();
    const picker = table.locator("select").first();
    const options = await picker
      .locator("option")
      .evaluateAll((els) =>
        els.map((el) => (el as HTMLOptionElement).value).filter(Boolean),
      );
    expect(options.sort()).toEqual(
      [
        "openai/gpt-6-luna",
        "upstage/solar-mini4",
        "stealth/space-bunny-alpha",
        "z-ai/glm-5.3-flash",
        "deepseek/deepseek-v4-flash",
        "mimo/mimo-v2.5",
      ].sort(),
    );
  });

  test("accounts tab renders the off-peak line and never stalls on Loading", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    // Fixture token 0 carries the live-shape snake_case offer (22–06 UTC at
    // 10/hr against a regular 15/hr): the fleet header renders its line once,
    // never one per account card.
    await expect(
      page.getByTestId("account-row").getByTestId("off-peak-line"),
    ).toHaveCount(0);
    const line = page.getByTestId("off-peak-line").first();
    await expect(line).toBeVisible();
    await expect(line).toContainText(/Off-peak/);
    // Fleet dedup: no two rendered lines carry identical copy.
    const texts = await page.getByTestId("off-peak-line").allTextContents();
    expect(new Set(texts.map((t) => t.trim())).size).toBe(texts.length);
    // The quote resolves client-side without throwing, so the panel leaves
    // the loading state behind instead of freezing on it.
    await expect(page.getByRole("status", { name: "Loading" })).toHaveCount(0);
  });

  test("offer with missing hours renders the account with no off-peak line", async ({
    page,
  }) => {
    const f = loadFixtures();
    const tokens = JSON.parse(JSON.stringify(f.tokens));
    const offer =
      tokens.tokens[0].freebucks.off_peak["deepseek/deepseek-v4-flash"];
    delete offer.start_hour_utc;
    delete offer.end_hour_utc;
    await mockDashboard(page, f, { tokens });
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    // A windowless offer resolves to no copy (never an Invalid Date throw),
    // so the fleet header renders no off-peak line — and Loading
    // clears instead of freezing the tab.
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(page.getByTestId("off-peak-line")).toHaveCount(0);
    await expect(page.getByRole("status", { name: "Loading" })).toHaveCount(0);
  });

  test("camelCase-keyed offer still renders the off-peak line", async ({
    page,
  }) => {
    const f = loadFixtures();
    const tokens = JSON.parse(JSON.stringify(f.tokens));
    tokens.tokens[0].freebucks = {
      prices: { "deepseek/deepseek-v4-flash": 10 },
      offPeak: {
        "deepseek/deepseek-v4-flash": {
          startHourUtc: 22,
          endHourUtc: 6,
          price: 10,
          regularPrice: 15,
        },
      },
    };
    await mockDashboard(page, f, { tokens });
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("tokens"));
    await page.getByRole("button", { name: "Allowances" }).click();
    // The wire-camelCase twin of the fixture offer renders the same fleet
    // line: assert the header render, not the absence of a throw — and never
    // one per account card.
    await expect(
      page.getByRole("heading", { name: "Account #1" }),
    ).toBeVisible();
    await expect(
      page.getByTestId("account-row").getByTestId("off-peak-line"),
    ).toHaveCount(0);
    const line = page.getByTestId("off-peak-line").first();
    await expect(line).toBeVisible();
    await expect(line).toContainText(/Off-peak/);
    // Fleet dedup: no two rendered lines carry identical copy.
    const texts = await page.getByTestId("off-peak-line").allTextContents();
    expect(new Set(texts.map((t) => t.trim())).size).toBe(texts.length);
  });
});
