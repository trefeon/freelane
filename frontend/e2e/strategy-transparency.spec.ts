import { expect, type Page, test } from "@playwright/test";
import {
  type Fixtures,
  loadFixtures,
  mockDashboard,
  type MockOverrides,
  mockSettingsOverlay,
  type OverlaySeed,
  type PostedSetting,
} from "./mocks.js";
import {
  adminUrl,
  requestLines,
  tokenRow,
  tokensPayload,
} from "./mock-data.js";
// Strategy transparency (probe-once lane): the Pool Strategy card explains
// itself — "How this runs" derives the live decision chain from the four
// owned keys through the gateway-owned queue defaults, "Next account" is the
// server-computed head-of-walk hint (GET /admin/api/pool/next-account) over
// the canonical pin list (pins on the tokens payload) and never guesses.
// One factory builds the fake backend (mock-data.ts), one route layer serves
// it (mocks.ts). Web-first assertions only: role/testid locators, no sleeps.
async function gotoStrategy(
  page: Page,
  fixtures: Fixtures,
  overrides: MockOverrides = {},
  seed: OverlaySeed[] = [],
) {
  await mockDashboard(page, fixtures, overrides);
  const posted: PostedSetting[] = [];
  await mockSettingsOverlay(page, posted, seed.length ? { seed } : {});
  await page.goto("http://127.0.0.1:4173/admin/#tokens");
  // The settings store fetches the catalog on mount; a second navigation
  // (same helper, new mocks) refetches it — wait for the response the
  // navigation just triggered rather than racing it.
  await page
    .waitForResponse(
      (r) => r.url().includes("/admin/api/config/meta") && r.status() === 200,
      { timeout: 5000 },
    )
    .catch(() => {});
  await page.getByRole("button", { name: "Strategy" }).click();
  return { posted };
}

test.describe("strategy transparency (mock backend)", () => {
  test("how-runs names the active preset numbers", async ({ page }) => {
    const f = loadFixtures();
    await gotoStrategy(page, f);
    const block = page.getByTestId("strategy-how-runs");
    await expect(block).toBeVisible();
    // Stock catalog defaults read as Balance (30s / 16): the posture line
    // names the preset and its numbers, not the preset file text.
    await expect(block).toContainText("Balance runs 3 slots per lane");
    await expect(block).toContainText(
      "parks 30s on a full lane (16 waiters), then spills",
    );
    // The five walk steps: index order → slot take → park → spill → tail,
    // plus the pin rule (nothing pinned in the stock fixtures).
    for (const step of [
      "Walk accounts #1",
      "Take a free slot",
      "A full lane parks",
      "Spill down the full index chain",
      "Tail:",
      "No pins",
    ]) {
      await expect(block).toContainText(step);
    }
  });

  test("next account renders the server hint lane", async ({ page }) => {
    const f = loadFixtures();
    await gotoStrategy(page, f, {
      nextAccount: {
        index: 0,
        email: "dev@example.com",
        warm: true,
        pinned_model: "",
      },
    });
    const next = page.getByTestId("strategy-next-account");
    await expect(next).toBeVisible();
    // The gateway names lane #1 warm; the card renders it verbatim.
    await expect(next).toContainText(
      "Account #1 (dev@example.com) — warm, live session.",
    );
  });

  test("next account renders a cold hinted lane", async ({ page }) => {
    const f = loadFixtures();
    const rows = [
      tokenRow(0, { locked: true }),
      tokenRow(1, {
        cooldown_active: true,
        cooldown_until: "2026-09-17T10:00:00Z",
      }),
      tokenRow(2, { session_status: "active" }),
    ];
    await gotoStrategy(page, f, {
      tokens: tokensPayload(rows),
      nextAccount: { index: 2, email: "acct2@example.com", warm: true },
    });
    const next = page.getByTestId("strategy-next-account");
    await expect(next).toContainText("Account #3");
    await expect(next).toContainText("warm, live session");
  });

  test("all parked lanes name no lane", async ({ page }) => {
    const f = loadFixtures();
    const parked = [
      tokenRow(0, { locked: true }),
      tokenRow(1, { ban_type: "hard" }),
    ];
    // No nextAccount override: the gateway answers ok:false and the card
    // renders the rule text without a name.
    await gotoStrategy(page, f, { tokens: tokensPayload(parked) });
    const nextParked = page.getByTestId("strategy-next-account");
    await expect(nextParked).toContainText("Every lane is parked");
    await expect(nextParked).not.toContainText("Account #");
  });

  test("unanimous pin renders its hinted lane", async ({ page }) => {
    const f = loadFixtures();
    const rows = [
      tokenRow(0, { pinned_model: "deepseek/deepseek-v4-flash" }),
      tokenRow(1),
    ];
    await gotoStrategy(
      page,
      f,
      {
        tokens: tokensPayload(rows, {
          pins: [{ key: "0", model: "deepseek/deepseek-v4-flash" }],
        }),
        nextAccount: {
          index: 0,
          email: "acct0@example.com",
          warm: false,
          pinned_model: "deepseek/deepseek-v4-flash",
        },
      },
      [
        {
          key: "PIN_MODEL",
          value: "0:deepseek/deepseek-v4-flash",
          source: "db",
        },
      ],
    );
    const next = page.getByTestId("strategy-next-account");
    await expect(next).toContainText("Account #1");
    await expect(next).toContainText(
      "head of the lane for deepseek/deepseek-v4-flash",
    );
  });

  test("split pins name no lane (never guess)", async ({ page }) => {
    const f = loadFixtures();
    const split = [
      tokenRow(0, { pinned_model: "deepseek/deepseek-v4-flash" }),
      tokenRow(1, { pinned_model: "z-ai/glm-5.2" }),
    ];
    // Canonical pins disagree: the card probes no model (selectedModel
    // null) and the gateway answers ok:false — no single lane is named.
    await gotoStrategy(
      page,
      f,
      {
        tokens: tokensPayload(split, {
          pins: [
            { key: "0", model: "deepseek/deepseek-v4-flash" },
            { key: "1", model: "z-ai/glm-5.2" },
          ],
        }),
      },
      [
        {
          key: "PIN_MODEL",
          value: "0:deepseek/deepseek-v4-flash;1:z-ai/glm-5.2",
          source: "db",
        },
      ],
    );
    const nextSplit = page.getByTestId("strategy-next-account");
    await expect(nextSplit).toContainText("no single lane is named");
    await expect(nextSplit).not.toContainText("Account #");
  });
});

// ── Merged from queue-telemetry.spec.ts (same queue surface) ──

// Queue-wait telemetry in the Logs console:
//   (a) a request whose chat trace carries the queue_wait_ms phase renders a
//       QUEUED chip stating the queue time (not tokens, not latency), and its
//       tooltip says what the wait means;
//   (b) a request that never parked renders no QUEUED chip at all (the phase
//       is absent server-side, so the chip must not be invented);
//   (c) the ACCT tooltip states the account's live/queued numbers from the
//       tokens payload, so an operator can tell a saturated account from a
//       free one.
// All fixtures are the parity-guarded pack (e2e/fixtures); the tokens payload
// is overridden per test with the telemetry numbers.

const ACTIVITY = adminUrl("activity");

test.describe("queue-wait telemetry", () => {
  test("a parked request shows its queue time as a QUEUED chip", async ({
    page,
  }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {
      logs: {
        entries: requestLines(
          "qw-parked",
          "total_ms=1820  queue_wait_ms=850  upstream_ttfb_ms=120  token=1",
        ),
      },
    });

    await page.goto(ACTIVITY);
    await expect(page.getByText("1 model request")).toBeVisible();

    const chip = page.getByText("QUEUED 850ms");
    await expect(chip).toBeVisible();
    // The chip states queue time and must not claim tokens or latency.
    await expect(chip).toHaveAttribute("title", /spill-lane queue/);
    await expect(chip).toHaveAttribute(
      "title",
      /not tokens, not request latency/,
    );
    // The queue chip is one badge, and it is the only queue badge here.
    await expect(page.getByText(/^QUEUED /)).toHaveCount(1);
  });

  test("a request that never parked shows no QUEUED chip", async ({ page }) => {
    const f = loadFixtures();
    await mockDashboard(page, f, {
      logs: {
        entries: requestLines(
          "qw-granted",
          "total_ms=920  upstream_ttfb_ms=110  token=1",
        ),
      },
    });

    await page.goto(ACTIVITY);
    await expect(page.getByText("1 model request")).toBeVisible();
    // No phase, no chip: an immediate grant must not render a 0ms badge.
    await expect(page.getByText(/^QUEUED /)).toHaveCount(0);
  });

  test("ACCT tooltip reports the account's live turns and waiters", async ({
    page,
  }) => {
    const f = loadFixtures();
    const tokens = JSON.parse(JSON.stringify(f.tokens)) as {
      tokens: Array<Record<string, unknown>>;
    };
    // Distinct numbers per account so a wrong lookup cannot pass: the ACCT
    // chip carries the 1-based account number ("Account #1"), which is pool
    // index 0 in the payload.
    tokens.tokens[0].live_turns = 2;
    tokens.tokens[0].queued_waiters = 1;
    tokens.tokens[0].oldest_waiter_ms = 1200;
    tokens.tokens[1].live_turns = 0;
    tokens.tokens[1].queued_waiters = 0;
    tokens.tokens[1].oldest_waiter_ms = 0;
    await mockDashboard(page, f, {
      tokens,
      logs: {
        entries: requestLines(
          "qw-acct",
          "total_ms=1820  queue_wait_ms=850  token=1",
        ),
      },
    });

    await page.goto(ACTIVITY);
    await expect(page.getByText("1 model request")).toBeVisible();

    const acct = page.getByTitle(/Pool account 1 — not token usage/);
    await expect(acct).toBeVisible();
    await expect(acct).toHaveAttribute("title", /2 live turns, 1 waiting/);
    await expect(acct).toHaveAttribute("title", /oldest wait 1200ms/);
    // Still the glossary text: a pool account index, never token usage.
    await expect(acct).toHaveAttribute("title", /not token usage/);
  });
});
