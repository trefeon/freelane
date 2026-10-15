import { test, expect } from "@playwright/test";
import { loadFixtures, mockDashboard, mockSettingsOverlay } from "./mocks.js";
import { adminUrl } from "./mock-data.js";
import { mockUsageRoutes } from "./mock-usage.js";
const flowAdmin = (hash: string) => `http://127.0.0.1:4173/admin/#${hash}`;

test.describe("dashboard plans (hermetic mocks)", () => {
  test("Models tab renders the /v1/models list once, cheapest first", async ({
    page,
  }) => {
    const f = loadFixtures();
    // Upstream prices maps carry models with no gateway agent binding;
    // the Models tab renders the served list once with live prices joined in.
    const pricedTokens = JSON.parse(JSON.stringify(f.tokens));
    pricedTokens.tokens[0].freebucks = {
      balance: 20,
      daily: { remaining: 20, limit: 25, reset_at: "2030-01-01T00:00:00Z" },
      wallet: { balance: 0 },
      monthly: { remaining: 9.63, limit: 10 },
      prices: {
        "upstage/solar-mini4": 0,
        "deepseek/deepseek-v4-flash": 15,
      },
    };
    await mockDashboard(page, f, { tokens: pricedTokens });
    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await page.getByRole("button", { name: "Catalog" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    // Single shared note: live upstream values are identical for every
    // account in the region (no per-account model lists anymore).
    await expect(page.getByTestId("models-note")).toContainText(
      "identical for every account in the region",
    );
    await expect(page.getByText("upstage/solar-mini4").first()).toBeVisible();
    await expect(
      page.getByText("deepseek/deepseek-v4-flash").first(),
    ).toBeVisible();
    // Tier rows ride the /v1/models surface with their reason, so the page
    // lists them too (limited-trial chip) instead of hiding them.
    await expect(
      page.getByText("anthropic/claude-fable-5.1").first(),
    ).toBeVisible();
    // Cheapest first: the 0-price row sorts above the priced row.
    const ids = await page.locator("table.fp-table td code").allTextContents();
    expect(ids.indexOf("upstage/solar-mini4")).toBeLessThan(
      ids.indexOf("deepseek/deepseek-v4-flash"),
    );
  });

  test("Models rows render NEW markers and training warnings", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await page.getByRole("button", { name: "Catalog" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    // Vendor-catalog copy renders verbatim: the freshness marker, the
    // data-training warning, and the single-label reasoning chip.
    await expect(page.getByText("NEW", { exact: true }).first()).toBeVisible();
    await expect(
      page.getByText("May use data for AI training").first(),
    ).toBeVisible();
    await expect(
      page.getByText("Reasoning: max*", { exact: true }).first(),
    ).toBeVisible();
  });

  test("Models lists the /v1/models surface (served + tier rows)", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await page.getByRole("button", { name: "Catalog" }).click();
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/models") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    // Models tab: table assertions stay, scoped to the merged page.
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();

    // Served stat counts usable rows while the list mirrors /v1/models: the
    // fixture's 18-row catalog holds 6 served models plus 5 tier rows
    // (paid-plan, limited trial) with their honest state chips; withdrawn
    // and tierless rows stay hidden, not greyed.
    await expect(page.getByText("6 of 11")).toBeVisible();
    await expect(page.getByText("18 registered · 50 agents")).toBeVisible();
    // Tier column renders; the pool column stays gone.
    await expect(page.getByText("Tier").first()).toBeVisible();
    await expect(page.locator("table").getByText("Pool")).toHaveCount(0);
    // 11 listable rows in the desktop table; tier cells render in both the
    // table and the mobile cards.
    await expect(page.locator("table tbody tr")).toHaveCount(11);
    await expect(page.getByTestId("model-tier")).toHaveCount(22);
    // Paid-plan rows carry their badge, the trial row its offer line;
    // withdrawn rows never render in either rendering.
    await expect(page.getByTestId("model-plan-required")).toHaveCount(8);
    await expect(page.getByTestId("model-withdrawn")).toHaveCount(0);
    await expect(page.getByTestId("model-offer")).toHaveCount(2);
    // Per-row tiers + status copy, scoped to the desktop table (one
    // rendering per row; the mobile cards carry the same copy).
    const table = page.getByRole("table");
    const want: Array<[string, string[], string]> = [
      ["openai/gpt-6-luna", ["full", "paid plan"], "served"],
      ["upstage/solar-mini4", ["limited", "full"], "served"],
      ["stealth/space-bunny-alpha", ["limited", "full"], "served"],
      ["z-ai/glm-5.3-flash", ["limited", "full", "paid plan"], "served"],
      [
        "deepseek/deepseek-v4-flash",
        ["limited", "full", "paid plan"],
        "served",
      ],
      ["mimo/mimo-v2.5", ["limited", "full"], "served"],
    ];
    // Tier rows render once each with their chips (plan-gated paid rows,
    // limited-trial offer row).
    const tierWant: Array<[string, string[]]> = [
      ["mimo/mimo-v2.6-pro", ["full", "paid plan"]],
      ["openai/gpt-6.1-sol", ["full", "paid plan"]],
      ["google/gemini-3.8-flash", ["full", "paid plan"]],
      ["meta/muse-spark-1.3-contributor", ["full", "paid plan"]],
      ["anthropic/claude-fable-5.1", ["limited trial"]],
    ];
    for (const [id, chips] of tierWant) {
      const row = table.locator("tbody tr").filter({ hasText: id });
      await expect(row).toHaveCount(1);
      for (const chip of chips) {
        await expect(row.getByTestId("model-tier")).toContainText(chip);
      }
    }
    for (const [id, chips, state] of want) {
      const row = table.locator("tbody tr").filter({ hasText: id });
      await expect(row).toHaveCount(1);
      await expect(row).toContainText(state);
      for (const chip of chips) {
        await expect(row.getByTestId("model-tier")).toContainText(chip);
      }
    }
    // Withdrawn and tierless rows never render in either rendering.
    for (const id of [
      "stealth/ox-alpha",
      "deepseek/deepseek-v4-pro",
      "minimax/minimax-m3",
      "meta/muse-spark-1.2-contributor",
      "openai/gpt-5.6-luna",
      "upstage/solar-pro4",
      "z-ai/glm-5.2",
    ]) {
      await expect(
        table.locator("tbody tr").filter({ hasText: id }),
      ).toHaveCount(0);
    }
    // The BETA stealth row carries its prompt-retention warning inline
    // (table scope: the mobile cards carry the same copy).
    await expect(
      table.getByText("Anonymous provider retains prompts").first(),
    ).toBeVisible();
    // No "referral" badge renders anywhere on the tab.
    await expect(page.getByText("referral", { exact: true })).toHaveCount(0);
    await expect(page.getByText("Referral grant")).toHaveCount(0);
    await expect(page.getByText("Referral only")).toHaveCount(0);
    await expect(page.getByText("low/high/max").first()).toBeVisible();
    await expect(page.getByText("Price").first()).toBeVisible();
  });

  test("Models sorts cheapest-first on the meter", async ({ page }) => {
    const f = loadFixtures();
    // Metered account: luna at 2/hr sorts above flash at 15/hr; unpriced
    // rows follow in catalog order.
    const pricedTokens = JSON.parse(JSON.stringify(f.tokens));
    pricedTokens.tokens[0].freebucks = {
      balance: 50,
      daily: { remaining: 30, limit: 75, reset_at: "2030-01-01T00:00:00Z" },
      wallet: { balance: 20 },
      monthly: { remaining: 20 },
      prices: {
        "openai/gpt-6-luna": 2,
        "deepseek/deepseek-v4-flash": 15,
      },
    };
    await mockDashboard(page, f, { tokens: pricedTokens });

    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await page.getByRole("button", { name: "Catalog" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    const rows = page.locator("table tbody tr");
    await expect(rows).toHaveCount(11);
    await expect(rows.first()).toContainText("openai/gpt-6-luna");
  });

  test("Models shows the trial row with its live offer", async ({ page }) => {
    const f = loadFixtures();
    const models = JSON.parse(JSON.stringify(f.models));
    // Spent trial: the shared pool still has sessions, this account's
    // slice is gone — the trial row renders anyway with its honest
    // trial-used line, mirroring the /v1/models surface.
    const fable = models.models.find(
      (m: { id: string }) => m.id === "anthropic/claude-fable-5.1",
    );
    fable.offer.user_remaining = 0;
    fable.offer.joinable = false;
    fable.offer.reason = "used";
    await mockDashboard(page, f, { models });

    await page.goto("http://127.0.0.1:4173/admin/#plans");
    await page.getByRole("button", { name: "Catalog" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    // Offer row renders in both renderings with the trial-used line.
    await expect(page.getByTestId("model-offer")).toHaveCount(2);
    const row = page
      .getByRole("table")
      .locator("tbody tr")
      .filter({ hasText: "anthropic/claude-fable-5.1" });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText("trial used");
  });

  test("models tab renders the Off-peak line on the quoted row", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("plans"));
    await page.getByRole("button", { name: "Catalog" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Models", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("deepseek/deepseek-v4-flash").first(),
    ).toBeVisible();
    // The resolved quote owns the badge copy: the deepseek row carries the
    // Off-peak line next to its live price.
    const row = page.locator("table tbody tr", {
      hasText: "deepseek/deepseek-v4-flash",
    });
    await expect(row.getByText(/Off-peak/)).toBeVisible();
  });

  test("plans one-shot restore lands on the Models tab", async ({ page }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await mockUsageRoutes(page, []);
    await page.addInitScript(() => {
      sessionStorage.setItem("fp-page-tab:plans", "models");
    });
    await page.goto(adminUrl("plans"));
    // Models tab active (pressed) with a served model row on screen.
    await expect(
      page.getByRole("button", { name: "Catalog", exact: true }),
    ).toHaveAttribute("aria-pressed", "true");
    await expect(
      page.getByText("deepseek/deepseek-v4-flash").first(),
    ).toBeVisible();
    // One-shot: the key is consumed, so a reload falls back to Accounts.
    await expect
      .poll(
        () => page.evaluate(() => sessionStorage.getItem("fp-page-tab:plans")),
        { timeout: 10_000 },
      )
      .toBe(null);
  });

  test("plans one-shot restore lands on Controls and consumes the key", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await mockUsageRoutes(page, []);
    await page.addInitScript(() => {
      sessionStorage.setItem("fp-page-tab:plans", "controls");
    });
    await page.goto(adminUrl("plans"));
    await expect(
      page.getByRole("button", { name: "Routing", exact: true }),
    ).toHaveAttribute("aria-pressed", "true");
    await expect(
      page.getByRole("heading", { name: "Usage Controls" }),
    ).toBeVisible();
    await expect
      .poll(
        () => page.evaluate(() => sessionStorage.getItem("fp-page-tab:plans")),
        { timeout: 10_000 },
      )
      .toBe(null);
  });

  test("models: copy model ID confirms Copied", async ({ page }) => {
    await mockDashboard(page, loadFixtures());
    await page.goto(flowAdmin("plans"));
    await page.getByRole("button", { name: "Catalog" }).click();
    await page.getByText("deepseek/deepseek-v4-flash").first().waitFor();
    await page.getByRole("button", { name: "Copy model ID" }).first().click();
    await expect(page.getByText("Copied").first()).toBeVisible();
  });

  test("models: failed load shows retry and recovers", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    let calls = 0;
    await page.unroute("**/admin/api/models*");
    await page.route("**/admin/api/models*", async (route) => {
      calls += 1;
      if (calls === 1) {
        await route.fulfill({ status: 500, body: "boom" });
      } else {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(f.models),
        });
      }
    });
    await page.goto(flowAdmin("plans"));
    await page.getByRole("button", { name: "Catalog" }).click();
    await page.getByRole("button", { name: "Retry" }).click();
    await expect(
      page.getByText("deepseek/deepseek-v4-flash").first(),
    ).toBeVisible();
  });
});
