import { expect, type Page, test } from "@playwright/test";
import { loadFixtures, mockDashboard } from "./mocks.js";
import {
  adminUrl,
  preciousToken,
  tokenRow,
  tokensPayload,
} from "./mock-data.js";
import {
  gotoPoolTokens,
  mockPool,
  mockPoolMutations,
  MODEL_A,
  MODEL_B,
} from "./mock-pool.js";

// Pool + accounts + tokens flows against the 22-row mock roster.
//
// drop-session-gate.spec.ts pins the phantom-row kill-switch gate, and
// interactions.spec.ts pins the 3-row reorder/clear/probe mechanics. This
// suite extends them at roster scale: priority order and its reorder,
// expand-details drawers, streak badges, Drop Session offered ONLY on live
// rows (active + instance + model + remaining), post-#608 expired-empty vs
// grace-keeps-live, drawer pin/unpin through the settings overlay, lock /
// remove, and the 2-slots-per-(account,model) ceiling across models.
// Web-first assertions only, role/label locators, no sleeps.
test.describe("pool accounts (mock roster)", () => {
  test.use({ expect: { timeout: 10_000 } });

  test("roster: 22 pooled accounts render in priority order", async ({
    page,
  }) => {
    await mockPool(page);
    const table = await gotoPoolTokens(page);
    await expect(table.locator("tbody tr")).toHaveCount(22);
    const first = table.locator("tbody tr").nth(0);
    const last = table.locator("tbody tr").nth(21);
    await expect(first.getByText("Account #1")).toBeVisible();
    await expect(first.getByText("acct0@example.com")).toBeVisible();
    await expect(last.getByText("Account #22")).toBeVisible();
    await expect(last.getByText("acct21@example.com")).toBeVisible();
    await expect(page.getByText("22 pooled token(s)").first()).toBeVisible();
  });

  test("reorder: move down swaps priority and posts from/to; edges hold", async ({
    page,
  }) => {
    const { state } = await mockPool(page);
    await mockPoolMutations(page, state);
    const table = await gotoPoolTokens(page);
    const rows = table.locator("tbody tr");
    await expect(
      rows.nth(0).getByRole("button", { name: "Move Up" }),
    ).toBeDisabled();
    await expect(
      rows.nth(0).getByRole("button", { name: "Move Down" }),
    ).toBeEnabled();
    await expect(
      rows.nth(21).getByRole("button", { name: "Move Down" }),
    ).toBeDisabled();
    await expect(
      rows.nth(21).getByRole("button", { name: "Move Up" }),
    ).toBeEnabled();

    const swapReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().endsWith("/admin/tokens/swap"),
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    await rows.nth(0).getByRole("button", { name: "Move Down" }).click();
    expect(await (await swapReq).postDataJSON()).toEqual({ from: 0, to: 1 });
    await refetch;
    await expect(page.getByText("Pool order updated.")).toBeVisible();
    // Priority flipped: the second account's email now leads the table.
    await expect(rows.nth(0).getByText("acct1@example.com")).toBeVisible();
    await expect(rows.nth(1).getByText("acct0@example.com")).toBeVisible();
  });

  test("expand: drawer shows the pin and its skip count; idle shows unlocked copy", async ({
    page,
  }) => {
    await mockPool(page);
    const table = await gotoPoolTokens(page);
    const pinned = table
      .locator("tbody tr")
      .filter({ hasText: "acct4@example.com" });
    await pinned.locator('button[aria-label*="Expand details"]').click();
    await expect(table.getByText("Pinned model").first()).toBeVisible();
    await expect(table.getByText(MODEL_B).first()).toBeVisible();
    await expect(
      table.getByText("5 request(s) routed elsewhere by this pin").first(),
    ).toBeVisible();

    // Opening a second drawer closes the first; the idle drawer carries the
    // unlocked-pin copy plus the no-session empty state.
    const idle = table
      .locator("tbody tr")
      .filter({ hasText: "acct9@example.com" });
    await idle.locator('button[aria-label*="Expand details"]').click();
    await expect(
      table
        .getByText(
          "Unlocked — serves any model. Pin one model to dedicate this account.",
        )
        .first(),
    ).toBeVisible();
    await expect(
      table.getByText("No active session or run for this auth token.").first(),
    ).toBeVisible();
  });

  test("streaks: live streak chip and dim no-streak state", async ({
    page,
  }) => {
    await mockPool(page);
    const table = await gotoPoolTokens(page);
    const hot = table
      .locator("tbody tr")
      .filter({ hasText: "acct8@example.com" });
    await expect(hot.locator('[aria-label="Streak 7 days"]')).toHaveText(
      /7d streak/,
    );
    const warm = table
      .locator("tbody tr")
      .filter({ hasText: "acct12@example.com" });
    await expect(warm.locator('[aria-label="Streak 3 days"]')).toHaveText(
      /3d streak/,
    );
    const cold = table
      .locator("tbody tr")
      .filter({ hasText: "acct9@example.com" });
    await expect(cold.locator('[aria-label="No streak"]')).toHaveText(
      /no streak/,
    );
  });

  test("drop session: only live rows offer it; killing converges to idle", async ({
    page,
  }) => {
    const { state } = await mockPool(page);
    await mockPoolMutations(page, state);
    const table = await gotoPoolTokens(page);
    // Live rows: spill heads on both models plus the precious holder.
    for (const email of [
      "acct0@example.com",
      "acct1@example.com",
      "acct3@example.com",
    ]) {
      const row = table.locator("tbody tr").filter({ hasText: email });
      const btn = row.getByRole("button", { name: "Drop Session" });
      await expect(btn).toBeVisible();
      await expect(btn).toBeEnabled();
    }
    // Idle, queued, quota-phantom (active but instanceless), expired, and
    // grace rows offer no kill switch.
    for (const email of [
      "acct2@example.com",
      "dev@example.com",
      "acct6@example.com",
      "acct7@example.com",
      "acct9@example.com",
    ]) {
      const row = table.locator("tbody tr").filter({ hasText: email });
      await expect(
        row.getByRole("button", { name: "Drop Session" }),
      ).toHaveCount(0);
    }
    await expect(table.getByText("queued", { exact: true })).toBeVisible();
    await expect(table.getByText("expired", { exact: true })).toBeVisible();
    await expect(table.getByText("grace drain", { exact: true })).toBeVisible();

    // Killing the spill head drops its session: the row goes idle and the
    // button is gone on the next fetch.
    const head = table
      .locator("tbody tr")
      .filter({ hasText: "acct0@example.com" });
    const dropReq = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().endsWith("/admin/tokens/0/drop-session"),
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await head.getByRole("button", { name: "Drop Session" }).click();
    await dropReq;
    await refetch;
    await expect(page.getByText("Session dropped.")).toBeVisible();
    await expect(
      head.getByRole("button", { name: "Drop Session" }),
    ).toHaveCount(0);
    await expect(head.getByText("idle", { exact: true })).toBeVisible();
  });

  test("expired rows carry no live facts; grace drain keeps them", async ({
    page,
  }) => {
    await mockPool(page);
    const table = await gotoPoolTokens(page);
    // Terminal expired row: the history (account, email) survives but the
    // Instance cell is the bare em dash — no instance, no model pill.
    const expired = table
      .locator("tbody tr")
      .filter({ hasText: "acct6@example.com" });
    await expect(expired.getByText("expired", { exact: true })).toBeVisible();
    await expect(expired.getByText("acct6@example.com")).toBeVisible();
    await expect(expired.getByText("—")).toBeVisible();
    await expect(expired.getByText(MODEL_A)).toHaveCount(0);
    await expect(expired.getByText("inst-grace07")).toHaveCount(0);
    // Grace drain: expiry crossed but in-flight runs still drain, so the
    // instance and model stay on screen.
    const grace = table
      .locator("tbody tr")
      .filter({ hasText: "acct7@example.com" });
    await expect(grace.getByText("grace drain", { exact: true })).toBeVisible();
    await expect(
      grace.getByText("inst-grace07-abcdefghijklmnop"),
    ).toBeVisible();
    await expect(grace.getByText(MODEL_A)).toBeVisible();
  });

  test("pin: drawer pin posts the overlay and refreshes; clear unpins", async ({
    page,
  }) => {
    const { posted, state } = await mockPool(page);
    const table = await gotoPoolTokens(page);
    const row = table
      .locator("tbody tr")
      .filter({ hasText: "acct8@example.com" });
    await row.locator('button[aria-label*="Expand details"]').click();
    // Scope to the desktop table: the mobile card twin renders the same
    // drawer off-screen (drop-session-gate pins the card path separately).
    // Pin a served row: withdrawn/tier-only catalog rows are listed on the
    // Models tab but never served, so the pin picker does not offer them.
    const pinSelect = table.getByLabel("Pin a model to this token");
    await pinSelect.selectOption(MODEL_A);

    // Await the POST *response*: the overlay mock records `posted` inside its
    // route handler, which runs after the request waiter fires.
    const postResp = page.waitForResponse(
      (r) =>
        r.request().method() === "POST" &&
        r.url().endsWith("/admin/api/settings") &&
        r.status() === 200,
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    await table.getByRole("button", { name: "Pin" }).click();
    // Stable identity: the drawer posts the account_id (email is the
    // fallback), never the roster position, so a later quarantine reindex
    // cannot retarget the pin.
    expect(await (await postResp).request().postDataJSON()).toEqual({
      key: "PIN_MODEL",
      value: `acct-id-08:${MODEL_A}`,
    });
    expect(posted).toEqual([
      { key: "PIN_MODEL", value: `acct-id-08:${MODEL_A}` },
    ]);
    // Converge the fake backend before the drawer's refetch lands.
    state.tokens[8].pinned_model = MODEL_A;
    await refetch;
    await expect(
      table.getByRole("button", { name: "Clear pin" }),
    ).toBeVisible();
    await expect(
      table.locator("code").filter({ hasText: MODEL_A }),
    ).toHaveCount(1);

    // Clearing the last pin DELETEs the overlay row (never POSTs empty):
    // the gateway 400s an empty PIN_MODEL write ("use DELETE to reset").
    const unpinResp = page.waitForResponse(
      (r) =>
        r.request().method() === "DELETE" &&
        r.url().endsWith("/admin/api/settings/PIN_MODEL") &&
        r.status() === 200,
    );
    const refetch2 = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    await table.getByRole("button", { name: "Clear pin" }).click();
    expect(posted.filter((p) => p.key === "PIN_MODEL")).toEqual([
      { key: "PIN_MODEL", value: `acct-id-08:${MODEL_A}` },
    ]);
    delete state.tokens[8].pinned_model;
    await refetch2;
    await expect(
      table
        .getByText(
          "Unlocked — serves any model. Pin one model to dedicate this account.",
        )
        .first(),
    ).toBeVisible();
  });

  test("lock: account leaves rotation with a locked chip; unlock rejoins", async ({
    page,
  }) => {
    const { state } = await mockPool(page);
    await mockPoolMutations(page, state);
    const table = await gotoPoolTokens(page);
    // Seeded states: the locked row offers Unlock, the cooldown row Clear.
    const seededLocked = table
      .locator("tbody tr")
      .filter({ hasText: "acct10@example.com" });
    await expect(
      seededLocked.getByText("locked", { exact: true }),
    ).toBeVisible();
    await expect(
      seededLocked.getByRole("button", { name: "Unlock" }),
    ).toBeVisible();
    const cooling = table
      .locator("tbody tr")
      .filter({ hasText: "acct11@example.com" });
    await expect(cooling.getByText("cooldown", { exact: true })).toBeVisible();
    await expect(cooling.getByRole("button", { name: "Clear" })).toBeVisible();

    const row = table
      .locator("tbody tr")
      .filter({ hasText: "acct9@example.com" });
    const lockReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().endsWith("/admin/tokens/9/lock"),
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await row.getByRole("button", { name: "Lock" }).click();
    await lockReq;
    await refetch;
    await expect(page.getByText("Account locked.")).toBeVisible();
    await expect(row.getByText("locked", { exact: true })).toBeVisible();
    await expect(row.getByRole("button", { name: "Unlock" })).toBeVisible();

    const unlockReq = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().endsWith("/admin/tokens/9/unlock-lock"),
    );
    const refetch2 = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await row.getByRole("button", { name: "Unlock" }).click();
    await unlockReq;
    await refetch2;
    await expect(page.getByText("Account unlocked.")).toBeVisible();
    await expect(row.getByRole("button", { name: "Lock" })).toBeVisible();
  });

  test("remove: account leaves the pool and the roster shrinks", async ({
    page,
  }) => {
    const { state } = await mockPool(page);
    await mockPoolMutations(page, state);
    const table = await gotoPoolTokens(page);
    await expect(table.locator("tbody tr")).toHaveCount(22);
    const row = table
      .locator("tbody tr")
      .filter({ hasText: "acct21@example.com" });
    const removeReq = page.waitForRequest(
      (r) => r.method() === "POST" && r.url().endsWith("/admin/tokens/remove"),
    );
    const refetch = page.waitForResponse(
      (r) => r.url().includes("/admin/api/tokens") && r.status() === 200,
    );
    page.once("dialog", (d) => d.accept());
    await row.getByRole("button", { name: "Remove" }).click();
    expect(await (await removeReq).postDataJSON()).toEqual({ token: 21 });
    await refetch;
    await expect(page.getByText("Account removed.")).toBeVisible();
    await expect(table.locator("tbody tr")).toHaveCount(21);
    await expect(table.getByText("acct21@example.com")).toHaveCount(0);
  });

  test("ceiling: 2 slots per account-model lane across the roster", async ({
    page,
  }) => {
    await mockPool(page, { loginPage: true });
    const metaResp = page.waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    );
    const table = await gotoPoolTokens(page);
    await metaResp;
    // Both lane caps live: MODEL_A head and MODEL_B head hold leased turns.
    const headA = table
      .locator("tbody tr")
      .filter({ hasText: "acct0@example.com" });
    await expect(headA.getByText("leased", { exact: true })).toBeVisible();
    await expect(headA.getByText(MODEL_A)).toBeVisible();
    const headB = table
      .locator("tbody tr")
      .filter({ hasText: "acct1@example.com" });
    await expect(headB.getByText("leased", { exact: true })).toBeVisible();
    await expect(headB.getByText(MODEL_B)).toBeVisible();
    // Honest ceiling: 2 per account x 22 accounts = 44 concurrent turns.
    await page.getByRole("button", { name: "Strategy" }).click();
    await expect(page.getByTestId("pool-ceiling")).toContainText(
      /2 per account.*22 accounts.*44 concurrent turns/,
    );
  });
});

// ── Merged from pool-table.spec.ts (same table: geometry pins live with the behavior pins) ──
/**
 * Pool → Accounts (TokenTable/TokenCard) geometry contract.
 *
 * The table is `table-auto` with a single slack-absorbing column (Account);
 * every other column hugs its content. These pins hold the shape that a
 * regression here breaks silently:
 *
 *  - an idle account (no live session) shows a bare em dash in Instance, and
 *    that column hugs it instead of reserving a band (the pre-#569
 *    fixed width floor on that column squeezed its neighbour to 36px of
 *    content, wrapped its text over five lines and inflated the row to 133px),
 *  - rows stay slim,
 *  - the table never pushes its card into horizontal scroll at any supported
 *    desktop width, and the stacked mobile cards never scroll at 390,
 *  - a live session keeps its model badge and the inline Drop Session control
 *    in the Instance cell (td 3), still clickable.
 *
 * Fixtures: the parity-guarded `e2e/fixtures` pack (loadFixtures default), the
 * same pack the shared harness uses; tokens are overridden per test.
 */

const WIDTHS = [1440, 1280, 1024] as const;
const MOBILE = { width: 390, height: 844 } as const;

/** Live session holder (MASQ precious shape) shared via mock-data.ts. */
function liveToken() {
  return preciousToken(0);
}

async function gotoPool(
  page: Page,
  tokens: Array<Record<string, unknown>>,
  width: number,
) {
  const f = loadFixtures();
  await mockDashboard(page, f, { tokens: tokensPayload(tokens) });
  await page.setViewportSize({ width, height: 900 });
  await page.goto("/admin/#tokens");
  const table = page.locator("table.fp-table");
  await expect(
    table.locator("tbody tr").first().getByText("Account #1"),
  ).toBeVisible({ timeout: 15000 });
  return table;
}

/** Same mock, for viewports where the desktop table is hidden (cards path). */
async function gotoPoolCards(
  page: Page,
  tokens: Array<Record<string, unknown>>,
) {
  const f = loadFixtures();
  await mockDashboard(page, f, { tokens: tokensPayload(tokens) });
  await page.setViewportSize({ ...MOBILE });
  await page.goto("/admin/#tokens");
  const cards = page.locator("div.lg\\:hidden").first();
  await expect(cards.getByText("Account #1").first()).toBeVisible({
    timeout: 15000,
  });
  return cards;
}

type ColumnMetrics = {
  label: string;
  headerWidth: number;
  cellWidth: number;
  cellTextWidth: number;
  cellText: string;
  cellOverflow: number;
};

type TableMetrics = {
  tableWidth: number;
  wrapperOverflow: number;
  docOverflow: number;
  rowHeight: number;
  columns: ColumnMetrics[];
};

/** Geometry of the first data row plus the scroll state of table and page. */
async function tableMetrics(page: Page): Promise<TableMetrics> {
  return page.evaluate(() => {
    const table = document.querySelector("table.fp-table");
    const firstRow = table?.querySelector("tbody tr");
    if (!table || !firstRow) throw new Error("pool table not rendered");
    const wrap = table.closest("div.overflow-x-auto");
    const textWidth = (el: Element) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return range.getBoundingClientRect().width;
    };
    const headers = Array.from(table.querySelectorAll("thead th"));
    const cells = Array.from(firstRow.querySelectorAll("td"));
    return {
      tableWidth: table.getBoundingClientRect().width,
      wrapperOverflow: wrap ? wrap.scrollWidth - wrap.clientWidth : 0,
      docOverflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
      rowHeight: firstRow.getBoundingClientRect().height,
      columns: headers.map((th, i) => {
        const cell = cells[i];
        const label = (th.textContent || "").trim();
        return {
          label,
          headerWidth: th.getBoundingClientRect().width,
          // The header label width is the floor for a hug column when the
          // cell itself holds less (a bare em dash, for instance).
          cellWidth: cell ? cell.getBoundingClientRect().width : 0,
          cellTextWidth: cell ? textWidth(cell) : 0,
          cellText: cell
            ? (cell.textContent || "").replace(/\s+/g, " ").trim()
            : "",
          cellOverflow: cell ? cell.scrollWidth - cell.clientWidth : 0,
        };
      }),
    };
  });
}

function column(metrics: TableMetrics, label: string): ColumnMetrics {
  const found = metrics.columns.find((c) => c.label === label);
  if (!found) throw new Error(`column ${label} missing`);
  return found;
}

/** Cell padding (8px per side) plus rounding slack for the hug check. */
const HUG_SLACK = 32;

test.describe("Pool accounts table geometry", () => {
  test("idle accounts show a bare dash while Instance absorbs the slack", async ({
    page,
  }) => {
    await gotoPool(
      page,
      [tokenRow(0, { email: "alpha@example.com" }), tokenRow(1)],
      1440,
    );
    const m = await tableMetrics(page);

    // Idle Instance holds a bare em dash with no truncation — but since the
    // Account→Instance flip it is the slack absorber, so it no longer hugs.
    const instance = column(m, "Instance");
    expect(instance.cellText).toBe("—");
    expect(instance.cellTextWidth).toBeLessThan(20);
    expect(instance.cellOverflow).toBe(0);

    // No other text column is wider than the wider of its header label and
    // its own content (Account hugs its first line by design; Instance takes
    // the card's slack).
    const col = column(m, "Status");
    const contentBound =
      Math.max(col.headerWidth, col.cellTextWidth) + HUG_SLACK;
    expect(col.cellWidth, "Status column width").toBeLessThanOrEqual(
      contentBound,
    );
    expect(col.cellOverflow, "Status cell overflow").toBe(0);
  });

  test("a one-account table stays one slim row", async ({ page }) => {
    for (const width of WIDTHS) {
      await gotoPool(
        page,
        [tokenRow(0, { email: "alpha@example.com" })],
        width,
      );
      const m = await tableMetrics(page);
      // Pre-change: 133px (a squeezed column wrapped its text to five lines inside 60px).
      expect(m.rowHeight, `row height at ${width}`).toBeLessThanOrEqual(64);
    }
  });

  test("no horizontal scroll at 1440/1280/1024, idle or live", async ({
    page,
  }) => {
    const payloads: Record<string, Array<Record<string, unknown>>> = {
      idle: [tokenRow(0), tokenRow(1)],
      live: [liveToken(), tokenRow(1)],
    };
    for (const width of WIDTHS) {
      for (const [name, tokens] of Object.entries(payloads)) {
        await gotoPool(page, tokens, width);
        const m = await tableMetrics(page);
        expect(
          m.wrapperOverflow,
          `${name} table at ${width}`,
        ).toBeLessThanOrEqual(1);
        expect(m.docOverflow, `${name} page at ${width}`).toBeLessThanOrEqual(
          1,
        );
      }
    }
  });

  test("stacked mobile cards stay scroll-free with usable tap targets", async ({
    page,
  }) => {
    const cards = await gotoPoolCards(page, [liveToken(), tokenRow(1)]);

    const overflow = await cards.evaluate(
      (el) => el.scrollWidth - el.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(1);
    const docOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(docOverflow).toBeLessThanOrEqual(1);

    const small = await cards.evaluate((el) =>
      Array.from(el.querySelectorAll("button"))
        .filter((b) => b.getBoundingClientRect().height > 0)
        .map((b) => ({
          label: (b.getAttribute("aria-label") || b.textContent || "").trim(),
          h: b.getBoundingClientRect().height,
          w: b.getBoundingClientRect().width,
        }))
        .filter((b) => b.h < 32 || b.w < 32)
        .map((b) => `${b.label}:${Math.round(b.w)}x${Math.round(b.h)}`),
    );
    expect(small).toEqual([]);
  });

  test("live session keeps badge + inline Drop Session, and drops on click", async ({
    page,
  }) => {
    for (const width of [1440, 1280, 1024]) {
      const table = await gotoPool(page, [liveToken(), tokenRow(1)], width);
      const row = table.locator("tbody tr").filter({ hasText: "Account #1" });
      const instanceCell = row.locator("td").nth(3);
      await expect(
        instanceCell.getByText("stealth/ox-alpha"),
        `model badge at ${width}`,
      ).toBeVisible();
      const drop = instanceCell.getByRole("button", { name: "Drop Session" });
      await expect(drop, `drop control at ${width}`).toBeVisible();
      // #564 keeps the kill switch in the Instance cell, never in Status.
      await expect(
        row.locator("td").nth(2).getByRole("button", { name: "Drop Session" }),
      ).toHaveCount(0);
    }

    // Reachable and wired: the click runs the confirm flow and POSTs the
    // per-token drop-session endpoint.
    const dropped: string[] = [];
    await page.route("**/admin/tokens/*/drop-session", async (route) => {
      dropped.push(route.request().url());
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true }),
      });
    });
    page.on("dialog", (dialog) => void dialog.accept());
    await page
      .locator("table.fp-table tbody tr")
      .filter({ hasText: "Account #1" })
      .locator("td")
      .nth(3)
      .getByRole("button", { name: "Drop Session" })
      .click();
    await expect.poll(() => dropped.length, { timeout: 5000 }).toBe(1);
    expect(dropped[0]).toContain("/admin/tokens/0/drop-session");
  });
  test("account column hugs the first line; the email truncates to it", async ({
    page,
  }) => {
    const longEmail = "very-long-operator-address-for-cap-check@example.com";
    const longId = "inst-ox99-abcdefghijklmnop-qrstuvwxyz-0123456789";
    // 15 rows so the widest first line (Account #15 + longest streak text)
    // defines the hugged column; row 1 carries the long email + live session.
    const tokens = Array.from({ length: 15 }, (_, i) =>
      tokenRow(i, i === 14 ? { streak: 128 } : {}),
    );
    tokens[0] = tokenRow(0, {
      email: longEmail,
      session_status: "active",
      session_instance: longId,
      session_model: "stealth/ox-alpha",
      session_remaining_seconds: 4620,
    });
    for (const width of [1280, 1024]) {
      const table = await gotoPool(page, tokens, width);
      const row = table.locator("tbody tr").filter({ hasText: "Account #1" });
      const accountCell = row.locator("td").nth(1);
      const firstLine = accountCell
        .locator('span:has-text("Account #1")')
        .locator("xpath=..");
      const emailSpan = accountCell.locator(`span[title="${longEmail}"]`);
      await expect(emailSpan).toBeVisible();
      // (a) the email is actually truncated to the hugged width, with the
      // full address kept in `title`.
      await expect(emailSpan).toHaveAttribute("title", longEmail);
      const emailGeom = await emailSpan.evaluate((el) => ({
        trunc: el.scrollWidth - el.clientWidth,
      }));
      expect(emailGeom.trunc, `email truncated at ${width}`).toBeGreaterThan(2);
      // (b) the first line (Account #N + streak badge) never wraps: it is
      // what defines the column width.
      const firstGeom = await firstLine.evaluate((el) => ({
        overflow: el.scrollWidth - el.clientWidth,
      }));
      expect(
        firstGeom.overflow,
        `first line fits at ${width}`,
      ).toBeLessThanOrEqual(1);
      // (c) the column takes the widest first line, not the email: every
      // account cell matches the widest row's first line plus padding.
      const widths = await table.evaluate(() => {
        const rows = Array.from(
          document.querySelectorAll("table.fp-table tbody tr"),
        );
        const firstOf = (r) => {
          const cell = r.querySelectorAll("td")[1];
          const name = Array.from(cell?.querySelectorAll("span") ?? []).find(
            (s) => (s.textContent || "").includes("Account #"),
          );
          return name?.parentElement ?? null;
        };
        const firsts = rows.map((r) => {
          const first = firstOf(r);
          return first ? first.getBoundingClientRect().width : 0;
        });
        const cells = rows.map(
          (r) => r.querySelectorAll("td")[1].getBoundingClientRect().width,
        );
        return {
          widestFirst: Math.max(...firsts),
          widestCell: Math.max(...cells),
        };
      });
      expect(
        widths.widestCell,
        `account column hugs widest first line at ${width}`,
      ).toBeLessThanOrEqual(widths.widestFirst + 40);
      // (d) Instance ELLIPSIS-truncates the long id (no-scroll contract):
      // full text stays in `title`, it never wraps, and the model chip +
      // Drop Session control stay visible beside it.
      const instanceCell = row.locator("td").nth(3);
      const idCode = instanceCell.locator(`code[title="${longId}"]`);
      await expect(idCode).toHaveText(longId);
      await expect(idCode).toHaveAttribute("title", longId);
      const idGeom = await idCode.evaluate((el) => ({
        overflow: el.scrollWidth - el.clientWidth,
        wrap: getComputedStyle(el).whiteSpace,
        ellipsis: getComputedStyle(el).textOverflow,
      }));
      expect(idGeom.wrap, "instance id never wraps").toBe("nowrap");
      expect(idGeom.ellipsis, "instance id ellipsizes").toBe("ellipsis");
      expect(
        idGeom.overflow,
        `instance id truncated at ${width}`,
      ).toBeGreaterThan(2);
      await expect(
        instanceCell.getByText("stealth/ox-alpha"),
        `model badge at ${width}`,
      ).toBeVisible();
      await expect(
        instanceCell.getByRole("button", { name: "Drop Session" }),
        `drop control at ${width}`,
      ).toBeVisible();
    }
  });

  test("idle rows show a bare dash with no Drop Session control", async ({
    page,
  }) => {
    const table = await gotoPool(page, [tokenRow(0)], 1280);
    const row = table.locator("tbody tr").filter({ hasText: "Account #1" });
    const instanceCell = row.locator("td").nth(3);
    expect(
      ((await instanceCell.textContent()) || "").replace(/\s+/g, " ").trim(),
    ).toBe("—");
    await expect(
      instanceCell.getByRole("button", { name: "Drop Session" }),
    ).toHaveCount(0);
  });

  test("live rows show full id plus model chip plus Drop Session", async ({
    page,
  }) => {
    const table = await gotoPool(page, [liveToken()], 1280);
    const row = table.locator("tbody tr").filter({ hasText: "Account #1" });
    const instanceCell = row.locator("td").nth(3);
    await expect(
      instanceCell.getByText("inst-ox99-abcdefghijklmnop"),
    ).toBeVisible();
    await expect(instanceCell.getByText("stealth/ox-alpha")).toBeVisible();
    await expect(
      instanceCell.getByRole("button", { name: "Drop Session" }),
    ).toBeVisible();
  });

  test("mobile cards cap the account email", async ({ page }) => {
    const longEmail = "very-long-operator-address-for-cap-check@example.com";
    const cards = await gotoPoolCards(page, [
      tokenRow(0, { email: longEmail }),
    ]);
    const emailSpan = cards.locator(`span[title="${longEmail}"]`).first();
    await expect(emailSpan).toBeVisible();
    const w = await emailSpan.evaluate(
      (el) => el.getBoundingClientRect().width,
    );
    expect(w, "mobile email box width").toBeLessThanOrEqual(130);
  });

  test("usage accounts list grids two cards per row on desktop", async ({
    page,
  }) => {
    const f = loadFixtures();
    const withQuota = (idx: number) =>
      tokenRow(idx, {
        freebucks: {
          balance: 50,
          daily: { remaining: 30, limit: 75 },
          wallet: { balance: 20 },
          monthly: { remaining: 20 },
        },
      });
    const payload = tokensPayload([
      withQuota(0),
      withQuota(1),
      withQuota(2),
      withQuota(3),
    ]);
    await mockDashboard(page, f, { tokens: payload });
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    const rows = page.getByTestId("account-row");
    await expect(rows.first()).toBeVisible({ timeout: 15000 });
    expect(await rows.count()).toBe(4);
    const boxes = await rows.evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        return { top: r.top, left: r.left, bottom: r.bottom };
      }),
    );
    // Card #2 shares card #1's row; card #3 starts the second row.
    expect(
      Math.abs(boxes[1].top - boxes[0].top),
      "second card same row",
    ).toBeLessThanOrEqual(2);
    expect(boxes[1].left, "second card to the right").toBeGreaterThan(
      boxes[0].left,
    );
    expect(boxes[2].top, "third card second row").toBeGreaterThan(
      boxes[0].bottom,
    );
    // Cards themselves unchanged: every inner fact still renders.
    const firstCard = rows.first();
    await expect(firstCard.getByTestId("freebucks-header")).toBeVisible();
    // The remade card states the spendable total once, with its decomposition;
    // the daily pool and the wallet follow it exactly once each.
    await expect(firstCard.getByTestId("freebucks-header")).toContainText(
      "50 Freebucks spendable · = 30 daily + 20 wallet",
    );
    await expect(firstCard).toContainText("Used 45 / 75");
    await expect(firstCard).toContainText("30 left");
    await expect(firstCard).toContainText("Wallet 20");
    // Roughly halves the list height vs the old single-column stack.
    const heights = await page.evaluate(() => {
      const ul = document.querySelector('ul[aria-label="Accounts"]');
      if (!ul) throw new Error("accounts list not rendered");
      const grid = ul.getBoundingClientRect().height;
      const prev = (ul as HTMLElement).style.cssText;
      (ul as HTMLElement).style.display = "flex";
      (ul as HTMLElement).style.flexDirection = "column";
      const stacked = ul.getBoundingClientRect().height;
      (ul as HTMLElement).style.cssText = prev;
      return { grid, stacked };
    });
    expect(
      heights.grid,
      `grid height ${heights.grid} vs stacked ${heights.stacked}`,
    ).toBeLessThan(heights.stacked * 0.75);
  });

  test("usage accounts list stays single-column at 390px", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {
      tokens: tokensPayload([tokenRow(0), tokenRow(1)]),
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/admin/#tokens");
    await page.getByRole("button", { name: "Allowances" }).click();
    const rows = page.getByTestId("account-row");
    await expect(rows.first()).toBeVisible({ timeout: 15000 });
    const boxes = await rows.evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        return { top: r.top, left: r.left, bottom: r.bottom };
      }),
    );
    // Stacked with no overlap or clipping.
    expect(
      Math.abs(boxes[1].left - boxes[0].left),
      "same column",
    ).toBeLessThanOrEqual(2);
    expect(boxes[1].top, "no overlap").toBeGreaterThanOrEqual(
      boxes[0].bottom - 1,
    );
    const docOverflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(docOverflow).toBeLessThanOrEqual(1);
  });
});

// ── Folded from table-overflow.spec.ts (owner geometry rule, pool surface only:
// the full 9-width × every-surface sweep lives in git history) ──
test.describe("pool table overflow guard", () => {
  for (const width of [1440, 390]) {
    test(`pool tokens never overflow their card at ${width}px`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockPool(page);
      await page.goto(adminUrl("tokens"));
      // Surface-agnostic wait: >= lg renders the table, < lg the stacked
      // cards (TokenTable hides the table below lg), and this guard measures
      // whichever one is on screen. The roster count is present in both.
      await expect(page.getByText("22 pooled token(s)").first()).toBeVisible();
      const overflows = await page.evaluate(() => {
        const out = [];
        for (const el of Array.from(
          document.querySelectorAll("table, .fp-card, .fp-inset"),
        )) {
          const over = el.scrollWidth - el.clientWidth;
          if (over > 1) {
            out.push(
              `${el.tagName.toLowerCase()}.${(el.className.baseVal ?? el.className ?? "").toString().split(" ")[0]} overflows by ${over}px`,
            );
          }
        }
        return out;
      });
      expect(overflows, overflows.join("\n")).toEqual([]);
    });
  }
});
