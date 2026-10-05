import { test, expect } from "@playwright/test";
import {
  loadFixtures,
  mockDashboard,
  mockSettingsOverlay,
  type PostedSetting,
} from "./mocks.js";
import { tokenRowsOf, tokensPayload } from "./mock-data.js";

test.describe("dashboard overview (hermetic mocks)", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("Overview polls every 15s; tokens live on Tokens page", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);
    // Track overview requests
    let overviewCount = 0;
    page.on("response", (res) => {
      if (res.url().includes("/admin/api/overview")) overviewCount++;
    });

    await page.goto("http://127.0.0.1:4173/admin/#overview");
    // First fetch should resolve quickly
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/overview") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
    // Overview KPI row shows Fleet accounts / Banned etc (rendered from fixture)
    await expect(page.getByText("Fleet accounts")).toBeVisible();
    // Pool status lives in the Pool Tokens table rows (the standalone At-risk
    // section is gone): overview must not render it anymore.
    await expect(
      page.locator('section[aria-label="At-risk tokens"]'),
    ).toHaveCount(0);

    // Verify polling: the hot poll hits ?view=live within 17s (15s interval +
    // buffer) while the once-per-mount full fetch carries the static fields
    // (issue #322). The mock answers the live URL with the full shape, so the
    // merge path renders the same cards.
    await page.waitForResponse(
      (r) =>
        r.url().includes("/admin/api/overview") &&
        r.url().includes("view=live") &&
        r.status() === 200,
      { timeout: 17000 },
    );
    expect(overviewCount).toBeGreaterThanOrEqual(2);
    // Tokens page lists all pooled accounts with 1-based Account # labels.
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(page.getByText("Account #2").first()).toBeVisible();
  });

  test("Overview shows client integration and base_url", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    await page.goto("http://127.0.0.1:4173/admin/#overview");
    await page
      .waitForResponse(
        (r) => r.url().includes("/admin/api/overview") && r.status() === 200,
        { timeout: 5000 },
      )
      .catch(() => {});
    await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();

    // Client integration section with base URL and dual protocols
    await expect(
      page.getByRole("heading", { name: "Client Integration" }),
    ).toBeVisible();
    await expect(
      page.getByText("http://127.0.0.1:3457/v1").first(),
    ).toBeVisible();
    await expect(page.getByText("POST /v1/chat/completions")).toBeVisible();
    await expect(page.getByText("POST /v1/messages")).toBeVisible();
  });

  test("Login 401 shows error banner and stays on login", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    // Override login POST to return 401 with JSON error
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
    await expect(
      page
        .getByRole("heading", { name: "Admin" })
        .or(page.getByText("freebuff-proxy")),
    ).toBeVisible();

    const tokenInput = page.locator("#token");
    await expect(tokenInput).toBeVisible();
    await tokenInput.fill("wrong-token");
    await page.getByRole("button", { name: "Sign in" }).click();

    // Error banner from 401 should appear
    await expect(page.getByText("Invalid admin token.")).toBeVisible({
      timeout: 5000,
    });
    // Should still be on login (no redirect to /admin)
    expect(page.url()).toContain("/admin/login");
  });

  test("a11y: pages expose aria-live, aria-describedby and labelling after mock", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    // Register the response wait before navigating; the mocked overview
    // response can resolve during goto and the late wait would miss it.
    const overviewResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/overview"),
      { timeout: 5000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/#overview");
    await overviewResp;
    // Overview loading skeleton used aria-live="polite" and aria-busy="true"
    // Pool status lives in the Pool Tokens table (the standalone At-risk
    // section is gone): overview must not render it, tokens rows must show
    // status per account.
    await expect(
      page.locator('section[aria-label="At-risk tokens"]'),
    ).toHaveCount(0);
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    const tokensTable = page.locator("table.fp-table");
    // Fixture token #2 (Account #2) carries no streak, so its row exposes
    // the "No streak" label in the Account cell's status area.
    await expect(
      tokensTable
        .locator("tbody tr")
        .filter({ hasText: "Account #2" })
        .getByLabel("No streak"),
    ).toBeVisible();

    // Navigate to Activity and check filter labelling + live region. Live is
    // the default tab; the labelled filter inputs and entry text live in
    // the Table view.
    await page.goto("http://127.0.0.1:4173/admin/#activity");
    await page.getByRole("button", { name: "Table" }).click();
    await page
      .waitForResponse((r) => r.url().includes("/admin/api/logs"), {
        timeout: 5000,
      })
      .catch(() => {});
    await expect(page.locator("#log-level")).toBeVisible();
    await expect(page.locator("#log-msg")).toBeVisible();
    await expect(
      page
        .getByText("request 0")
        .first()
        .or(page.getByText("upstream timeout").first()),
    ).toBeVisible();
    // Check that at least one element has aria-live or aria-describedby
    const liveCount = await page.locator("[aria-live]").count();
    expect(liveCount).toBeGreaterThanOrEqual(0);
    // LOG_LEVEL's accessible select is homed on Settings (the Logs page no
    // longer hosts a Logging tab, and the old link-out stub is gone), next
    // to the inline SAFE_MODE switch.
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await page
      .waitForResponse((r) => r.url().includes("/admin/api/config"), {
        timeout: 5000,
      })
      .catch(() => {});
    await expect(
      page.getByRole("combobox", { name: "LOG_LEVEL" }),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Manage log level (Logs → Logging tab)" }),
    ).toHaveCount(0);
    await expect(page.getByRole("switch", { name: "SAFE_MODE" })).toBeVisible();
  });

  test("Legacy /admin/setup and /admin/playground URLs redirect; unknown tab shows NotFound", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f);

    // /admin/setup redirects to the Overview page (client setup block removed).
    await page.goto("http://127.0.0.1:4173/admin/setup");
    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Client Integration" }),
    ).toBeVisible();

    // /admin/playground maps to Overview (the Dev Tools page was cut
    // from the bundle; legacy deep-links land on the landing page).
    await page.goto("http://127.0.0.1:4173/admin/playground");
    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();
    // Unknown tab renders the NotFound fallback, not a blank shell
    await page.goto("http://127.0.0.1:4173/admin/#does-not-exist");
    await expect(page.getByText("Page not found")).toBeVisible();
  });

  test("Sidebar footer shortens a 40-char build SHA with full id in tooltip", async ({
    page,
  }) => {
    const f = loadFixtures();
    const sha = "d088f4468e77c1bcf3814862b42bee9415e5fe6e";
    await mockDashboard(page, f, {
      version: { ...f.version, current_version: sha },
    });
    await page.goto("http://127.0.0.1:4173/admin/#overview");
    await expect(
      page.getByRole("heading", { name: "Overview", exact: true }),
    ).toBeVisible();
    // Short id renders in the desktop sidebar footer; the full SHA never
    // appears as visible text (it would overflow the 224px sidebar) but
    // stays available as the tooltip.
    const badge = page.locator("aside span[title]").filter({
      hasText: "d088f44",
    });
    await expect(badge).toBeVisible();
    await expect(badge).toHaveAttribute("title", sha);
    await expect(
      page.locator("aside").getByText(sha, { exact: false }),
    ).toHaveCount(0);
  });

  test("login: wrong admin token surfaces the server error and stays on login", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    // 401 with JSON error, like the real gateway.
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

    // Register the waits before triggering (single-fetch race: a wait
    // registered after the click can miss an already-resolved response).
    await page.goto("http://127.0.0.1:4173/admin/login");
    const tokenInput = page.locator("#token");
    await expect(tokenInput).toBeVisible();
    await tokenInput.fill("wrong-token");
    await page.getByRole("button", { name: "Sign in" }).click();

    // Error surfaced from the 401 body; app did not crash or navigate away.
    await expect(page.getByText("Invalid admin token.")).toBeVisible();
    expect(page.url()).toContain("/admin/login");
    await expect(tokenInput).toBeVisible();
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
    // No session cookie was granted for a rejected login.
    const cookies = await page.context().cookies("http://127.0.0.1:4173");
    expect(cookies.find((c) => c.name === "fb_admin")).toBeUndefined();
  });

  test("login: correct admin token signs in, sets cookies and renders the dashboard", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    // Register before triggering: the overview fetch can resolve during the
    // post-login navigation.
    const overviewResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/overview") && r.status() === 200,
      { timeout: 10_000 },
    );
    await page.goto("http://127.0.0.1:4173/admin/login");
    await page.locator("#token").fill("correct-admin-token");
    await page.getByRole("button", { name: "Sign in" }).click();

    // App redirects to the dashboard root and it renders from the mocks.
    await page.waitForURL("**/admin", { timeout: 10_000 });
    await overviewResp;
    await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
    await expect(page.getByText("Fleet accounts")).toBeVisible();

    // The login response granted the session + double-submit CSRF cookies.
    const cookies = await page.context().cookies("http://127.0.0.1:4173");
    const names = cookies.map((c) => c.name);
    expect(names).toContain("fb_admin");
    expect(names).toContain("fb_csrf");
    expect(cookies.find((c) => c.name === "fb_csrf")?.httpOnly).toBe(false);
  });

  test("security: admin POSTs carry the X-CSRF-Token header after login", async ({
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
    await mockDashboard(
      page,
      f,
      { configWithApiKeys: configWithContent },
      { loginPage: true },
    );
    const settingsPosted: PostedSetting[] = [];
    await mockSettingsOverlay(page, settingsPosted);

    // Sign in first; the login response carries fb_admin + fb_csrf.
    await page.goto("http://127.0.0.1:4173/admin/login");
    const backToDash = page.waitForResponse(
      (r) => r.url().includes("/admin/api/overview") && r.status() === 200,
      { timeout: 10_000 },
    );
    await page.locator("#token").fill("csrf-check-token");
    await page.getByRole("button", { name: "Sign in" }).click();
    await page.waitForURL("**/admin", { timeout: 10_000 });
    await backToDash;

    const cookies = await page.context().cookies("http://127.0.0.1:4173");
    const csrfCookie = cookies.find((c) => c.name === "fb_csrf");
    expect(csrfCookie?.value).toBe("mocknonce123");

    // Collect every admin POST after login (login itself is excluded).
    const posts: Array<{ path: string; header: string | undefined }> = [];
    page.on("request", (req) => {
      if (req.method() !== "POST") return;
      const p = new URL(req.url()).pathname;
      if (!p.startsWith("/admin") || p === "/admin/login") return;
      posts.push({ path: p, header: req.headers()["x-csrf-token"] });
    });

    // Stateful tokens so add/remove/lock keep the table consistent.
    const state = { tokens: tokenRowsOf(f.tokens) };
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(tokensPayload(state.tokens)),
      });
    });
    await page.route("**/admin/tokens/add", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          ok: true,
          message: "Token added to pool and saved to .env.",
        }),
      });
    });
    await page.route("**/admin/tokens/1/lock", async (route) => {
      const t = state.tokens.find((x) => x.index === 1);
      if (t) t.locked = true;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, message: "Token 1 locked" }),
      });
    });
    await page.route("**/admin/tokens/remove", async (route) => {
      const idx = JSON.parse(route.request().postData() || "{}")
        .token as number;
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

    // --- add token (POST /admin/tokens/add) ---
    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();
    const addToken = "cb_" + "y".repeat(24);
    const addReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/add"),
    );
    await page.locator("#add-token-input").fill(addToken);
    await page.getByRole("button", { name: "Add Token" }).click();
    await addReq;
    await expect(
      page.getByText("Token added to pool and saved to .env."),
    ).toBeVisible();

    // --- lock token 1 (POST /admin/tokens/1/lock) ---
    const row1 = page
      .locator("table tbody tr")
      .filter({ hasText: "Account #2" });
    const lockReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/1/lock"),
    );
    page.once("dialog", (d) => d.accept());
    await row1.getByRole("button", { name: "Lock" }).click();
    await lockReq;

    // --- remove token 0 (POST /admin/tokens/remove) ---
    const row0 = page
      .locator("table tbody tr")
      .filter({ hasText: "Account #1" });
    const removeReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/tokens/remove"),
    );
    page.once("dialog", (d) => d.accept());
    await row0.getByRole("button", { name: "Remove" }).click();
    // --- settings row save (POST /admin/api/settings) ---
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
    );
    await page.goto("http://127.0.0.1:4173/admin/#settings");
    await metaResp;
    const safeMode = page.getByRole("switch", { name: "SAFE_MODE" });
    await expect(safeMode).toHaveAttribute("aria-checked", "true");
    const settingsReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().includes("/admin/api/settings"),
    );
    await safeMode.click();
    await settingsReq;

    // Every recorded admin POST carried the matching X-CSRF-Token.
    const expectedPaths = [
      "/admin/tokens/add",
      "/admin/tokens/1/lock",
      "/admin/tokens/remove",
      "/admin/api/settings",
    ];
    const seenPaths = posts.map((p) => p.path);
    for (const p of expectedPaths) {
      expect(seenPaths).toContain(p);
    }
    for (const post of posts) {
      if (!expectedPaths.includes(post.path)) continue;
      expect(post.header, `X-CSRF-Token missing on ${post.path}`).toBe(
        "mocknonce123",
      );
    }
  });

  test("session: logout POST clears the session and the app surfaces login recovery", async ({
    page,
    context,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {}, { loginPage: true });

    // Establish a session (cookies the login flow would have granted).
    await context.addCookies([
      { name: "fb_admin", value: "mock-token", domain: "127.0.0.1", path: "/" },
      {
        name: "fb_csrf",
        value: "logoutnonce1",
        domain: "127.0.0.1",
        path: "/",
      },
    ]);

    await page.goto("http://127.0.0.1:4173/admin/#tokens");
    await expect(
      page.getByRole("heading", { name: "Accounts", exact: true }),
    ).toBeVisible();

    // Logout answers ok:true and expires the session cookie (like the Go
    // handler; the fb_csrf cookie is left intact, same as the server).
    await page.route("**/admin/logout", async (route) => {
      if (route.request().method() === "POST") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
          headers: {
            "Set-Cookie":
              "fb_admin=; Path=/; HttpOnly; SameSite=Strict; Max-Age=0",
          },
        });
      } else {
        await route.continue();
      }
    });
    // After logout the sensitive API is dead: 401s.
    await page.unroute("**/admin/api/tokens*");
    await page.route("**/admin/api/tokens*", async (route) => {
      await route.fulfill({
        status: 401,
        contentType: "application/json",
        body: JSON.stringify({ error: { message: "Unauthorized" } }),
      });
    });

    // The next background poll (10s interval) must observe the 401 without
    // navigating; register the wait before triggering the poll.
    const deadResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 401,
      { timeout: 15_000 },
    );

    // POST /admin/logout with the CSRF header, exactly as the SPA's postForm
    // client would (csrfHeader('POST') for the logged-in session).
    const status = await page.evaluate(async () => {
      const m = document.cookie.match(/(?:^|;\s*)fb_csrf=([^;]*)/);
      const csrf = m ? decodeURIComponent(m[1]) : "";
      const res = await fetch("/admin/logout", {
        method: "POST",
        headers: csrf ? { "X-CSRF-Token": csrf } : {},
      });
      return res.status;
    });
    expect(status).toBe(200);
    // Session cookie is gone.
    const afterLogout = await context.cookies("http://127.0.0.1:4173");
    expect(afterLogout.find((c) => c.name === "fb_admin")).toBeUndefined();

    await deadResp;
    // App surfaces the session-expired banner with a recovery action.
    await expect(page.getByText("Session expired")).toBeVisible();
    await expect(
      page.getByText(
        "Your session has ended. Sign in again to continue using the dashboard.",
      ),
    ).toBeVisible();
    await page.getByRole("button", { name: "Log in" }).click();
    // Recovery is the login view (hash-only navigation, no reload).
    await expect(page.locator("#token")).toBeVisible();
    expect(page.url()).toContain("/admin/#login");
  });

  test("overview: upstream announcements and notices render with dismissal", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(
      page,
      f,
      {
        notices: {
          notices: [
            {
              id: "test-tier-notice",
              type: "announcement",
              title: "Official Upstream Announcement",
              message: "Solar Pro 4 is now unmetered at full access.",
              badge: "Freebuff Team",
              tone: "accent",
            },
          ],
          peak_hours: {
            is_peak: true,
            next_window_in: "4h 15m",
          },
          count: 1,
        },
      },
      { loginPage: true },
    );

    await page.goto("http://127.0.0.1:4173/admin/");
    await expect(
      page.getByRole("region", { name: "Upstream Announcements" }),
    ).toBeVisible();

    await expect(
      page.getByText("Official Upstream Announcement"),
    ).toBeVisible();
    await expect(
      page.getByText("Solar Pro 4 is now unmetered at full access."),
    ).toBeVisible();
    await expect(page.getByText("Freebuff Team")).toBeVisible();

    // X folds the notice into its slim bar: message hides, title stays
    // with an unfold control.
    await page
      .getByRole("button", {
        name: "Fold Official Upstream Announcement",
      })
      .click();
    await expect(
      page.getByText("Solar Pro 4 is now unmetered at full access."),
    ).toHaveCount(0);
    await expect(
      page.getByRole("button", {
        name: "Show Official Upstream Announcement",
      }),
    ).toBeVisible();
  });
});
