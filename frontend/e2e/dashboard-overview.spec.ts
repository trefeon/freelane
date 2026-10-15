import { test, expect } from "@playwright/test";
import { loadFixtures, mockDashboard, mockSettingsOverlay } from "./mocks.js";
import { adminUrl } from "./mock-data.js";

// Dashboard overview / shell journey (lane era): the lane summary renders
// from GET /admin/api/lanes + GET /admin/api/usage, the client-integration
// block survives, legacy pooled-era URLs redirect to surviving pages, and the
// login flow issues the renamed fl_admin / fl_csrf cookie pair.

const ORIGIN = "http://127.0.0.1:4173";

test.describe("dashboard overview (hermetic mocks)", () => {
  test("Overview renders the lane summary, usage KPIs and client integration", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("overview"));

    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();
    await expect(page.getByTestId("lane-count")).toHaveText("2 lanes");

    // Lane table (desktop, lg+): both fixture lanes with their endpoints.
    const table = page.locator("table.fp-table").first();
    await expect(table.getByText("mocklane", { exact: true })).toBeVisible();
    await expect(table.getByText("secondlane", { exact: true })).toBeVisible();
    await expect(table.getByText("https://lane.example.com/v1")).toBeVisible();

    // Usage KPIs joined from the usage fixture: 1240 in + 480 out = 1,720.
    await expect(page.getByText("1,720")).toBeVisible();

    // Client integration block survives the pool removal.
    await expect(page.getByText("Gateway Base URL")).toBeVisible();
    await expect(page.getByText("POST /v1/chat/completions")).toBeVisible();
    await expect(page.getByText(`${ORIGIN}/v1`)).toBeVisible();
  });

  test("Models renders the served lane catalog with spec locks and aliases", async ({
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
    await expect(
      table.getByText("mocklane/vendor/model:free", { exact: true }),
    ).toBeVisible();
    await expect(table.getByText("mock-fast", { exact: true })).toBeVisible();
    await expect(
      table.getByText("secondlane/some/model:free", { exact: true }),
    ).toBeVisible();
    await expect(table.getByText("128k", { exact: true })).toBeVisible();
  });

  test("Playground renders the probe form while DEVTOOLS_ENABLED is on", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("playground"));

    await expect(
      page.getByRole("heading", { name: "Playground", exact: true }),
    ).toBeVisible();
    await expect(page.locator("#pg-model")).toHaveValue(
      "mocklane/vendor/model:free",
    );
    await expect(page.locator("#pg-prompt")).toBeVisible();
    await expect(page.getByRole("button", { name: "Run" })).toBeVisible();
  });

  test("Playground states the gate when DEVTOOLS_ENABLED is off", async ({
    page,
  }) => {
    const f = loadFixtures();
    const config = JSON.parse(JSON.stringify(f.config));
    for (const row of config.effective) {
      if (row.key === "DEVTOOLS_ENABLED") row.value = "false";
    }
    config.env_content = "LISTEN_ADDR=127.0.0.1:3457\n";
    await mockDashboard(page, f, { config });
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("playground"));

    await expect(page.getByText("Dev tools are disabled")).toBeVisible();
    await expect(page.getByRole("button", { name: "Run" })).toHaveCount(0);
  });

  test("Legacy pooled-era URLs redirect to surviving pages", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);

    await page.goto(`${ORIGIN}/admin/setup`);
    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();

    await page.goto(adminUrl("tokens"));
    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();

    await page.goto(adminUrl("plans"));
    await expect(
      page.getByRole("heading", { name: "Models", exact: true }),
    ).toBeVisible();

    await page.goto(adminUrl("config"));
    await expect(
      page.getByRole("heading", { name: "Settings", exact: true }),
    ).toBeVisible();

    await page.goto(adminUrl("nope"));
    await expect(page.getByText("Page not found")).toBeVisible();
  });

  test("login: correct token sets fl_admin + fl_csrf and renders the overview", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures(), {}, { loginPage: true });
    await mockSettingsOverlay(page, []);
    await page.goto(`${ORIGIN}/admin/login`);

    await page.locator("#token").fill("secret");
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();

    const cookies = await page.context().cookies(ORIGIN);
    const names = cookies.map((c) => c.name);
    expect(names).toContain("fl_admin");
    expect(names).toContain("fl_csrf");
    expect(cookies.find((c) => c.name === "fl_csrf")?.httpOnly).toBe(false);

    // The SPA reads the renamed nonce cookie for its double-submit header.
    const nonce = await page.evaluate(() => {
      const m = document.cookie.match(/(?:^|;\s*)fl_csrf=([^;]*)/);
      return m ? decodeURIComponent(m[1]) : "";
    });
    expect(nonce).toBe("mocknonce123");
  });

  test("login: wrong token surfaces the server error and stays on login", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    // Later route wins: model a rejected login like the Go handler.
    await page.route("**/admin/login", async (route) => {
      if (route.request().method() === "POST") {
        await route.fulfill({
          status: 401,
          contentType: "application/json",
          body: JSON.stringify({ error: "Invalid password." }),
        });
      } else {
        await route.continue();
      }
    });
    await page.goto(`${ORIGIN}/admin/login`);

    await page.locator("#token").fill("wrong");
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(page.getByText("Invalid password.")).toBeVisible();
    await expect(page.locator("#token")).toBeVisible();
  });

  test("a11y: the skip link drives focus into the main content", async ({
    page,
  }) => {
    await mockDashboard(page, loadFixtures());
    await mockSettingsOverlay(page, []);
    await page.goto(adminUrl("overview"));

    await page.keyboard.press("Tab");
    const skip = page.getByRole("link", { name: "Skip to content" });
    await expect(skip).toBeFocused();
    await skip.press("Enter");
    await expect(page.locator("#main-content")).toBeFocused();
  });
});
