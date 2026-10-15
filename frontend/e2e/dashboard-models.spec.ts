import { test, expect } from "@playwright/test";
import { loadFixtures, mockDashboard, mockSettingsOverlay } from "./mocks.js";
import { adminUrl } from "./mock-data.js";

// Models page (lane era, S4): the catalog renders from GET /admin/api/lanes —
// canonical ids, lane chips, aliases, measured spec locks and wire-shape
// chips — with honest empty states when no lane is registered or MODELS_ALLOW
// gates every model, and a retry path on a failed load.

test.describe("dashboard models (hermetic mocks)", () => {
  test("Models renders the served catalog with lanes, aliases and spec locks", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("models"));

    await expect(
      page.getByRole("heading", { name: "Models", exact: true }),
    ).toBeVisible();
    await expect(page.getByTestId("models-note")).toContainText(
      "3 models served across 2 lanes",
    );

    const table = page.locator("table.fp-table").first();
    // Canonical ids, one row per served lane model.
    await expect(
      table.getByText("mocklane/vendor/model:free", { exact: true }),
    ).toBeVisible();
    await expect(
      table.getByText("mocklane/vendor/second:free", { exact: true }),
    ).toBeVisible();
    await expect(
      table.getByText("secondlane/some/model:free", { exact: true }),
    ).toBeVisible();
    // Lane chips + alias chip.
    await expect(
      table.getByText("mocklane", { exact: true }).first(),
    ).toBeVisible();
    await expect(table.getByText("mock-fast", { exact: true })).toBeVisible();
    // Measured spec locks (compact) and wire shapes.
    await expect(table.getByText("128k", { exact: true })).toBeVisible();
    await expect(table.getByText("32k", { exact: true })).toBeVisible();
    await expect(
      table.getByText("responses", { exact: true }).first(),
    ).toBeVisible();
  });

  test("Models empty state names MODELS_ALLOW when every model is gated", async ({
    page,
  }) => {
    const f = loadFixtures();
    const lanes = JSON.parse(JSON.stringify(f.lanes));
    for (const lane of lanes.lanes) lane.models = [];
    await mockDashboard(page, f, { lanes });
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("models"));

    await expect(page.getByText("No served models")).toBeVisible();
    await expect(page.getByText(/MODELS_ALLOW/)).toBeVisible();
  });

  test("Models empty state names the empty lane table", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, { lanes: { lanes: [] } });
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("models"));

    await expect(page.getByText("No lanes registered")).toBeVisible();
  });

  test("Models failed load shows retry and recovers", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    await mockSettingsOverlay(page, []);
    // Later route wins: the first lanes fetch fails, then the fixture
    // answers (the Retry click drives the second call).
    let calls = 0;
    await page.route("**/admin/api/lanes*", async (route) => {
      calls += 1;
      if (calls <= 1) {
        await route.fulfill({
          status: 500,
          contentType: "application/json",
          body: JSON.stringify({ ok: false, message: "lane table exploded" }),
        });
      } else {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(f.lanes),
        });
      }
    });

    await page.goto(adminUrl("models"));
    await expect(page.getByTestId("inline-error")).toContainText(
      "lane table exploded",
    );
    await page.getByRole("button", { name: "Retry" }).click();
    await expect(page.getByTestId("models-note")).toContainText(
      "3 models served across 2 lanes",
    );
  });

  test("Models: copying a model id confirms Copied", async ({ page }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("models"));

    await page.getByRole("button", { name: "Copy model ID" }).first().click();
    await expect(
      page.getByRole("button", { name: "Copied" }).first(),
    ).toBeVisible();
  });
});
