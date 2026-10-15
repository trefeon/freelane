// Trimmed purge: contract cases only (was 40 its of display permutations;
// the dropped variants re-pinned implementation formatting, not the wire
// contract — one figure per fact stays pinned below).
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  formatFreebucks,
  firstTabListPriceFor,
  freebucksDisplayModel,
  freebucksResetLine,
  isAbsoluteResetTimestamp,
  offPeakCopy,
  streakBonusNote,
} from "./freebucks.js";

const LUNA = "openai/gpt-6-luna";

describe("firstTabListPriceFor (struck-only-when-moved)", () => {
  it("returns the list price when the offer moved the row", () => {
    const fb = {
      prices: { [LUNA]: 5 },
      list_prices: { [LUNA]: 15 },
      first_tab_discount: { amount: 10, available: true },
    };
    assert.equal(firstTabListPriceFor(fb, LUNA), 15);
  });
  it("pre-listPrices-no-strike: a quote without listPrices never guesses", () => {
    const fb = {
      prices: { [LUNA]: 5 },
      first_tab_discount: { amount: 10, available: true },
    };
    assert.equal(firstTabListPriceFor(fb, LUNA), undefined);
  });
});

describe("offPeakCopy (active vs upcoming)", () => {
  // Window 00:00-08:00 UTC at price 5 against regular 15.
  const offer = {
    startHourUtc: 0,
    endHourUtc: 8,
    price: 5,
    regularPrice: 15,
  };
  const at = (iso) => Date.parse(iso);

  it("active: the resolved quote owns the price, detail names the regular", () => {
    const fb = {
      prices: { [LUNA]: 5 },
      off_peak: { [LUNA]: offer },
    };
    const copy = offPeakCopy(fb, LUNA, {
      now: at("2026-09-18T04:00:00Z"),
      timeZone: "UTC",
    });
    assert.equal(copy.active, true);
    assert.equal(copy.badge, "Off-peak");
    assert.match(copy.detail, /normally 15\/hr/);
  });
  it("upcoming: detail names the off-peak price and window", () => {
    const fb = {
      prices: { [LUNA]: 15 },
      off_peak: { [LUNA]: offer },
    };
    const copy = offPeakCopy(fb, LUNA, {
      now: at("2026-09-18T12:00:00Z"),
      timeZone: "UTC",
    });
    assert.equal(copy.active, false);
    assert.match(copy.detail, /Off-peak 5\/hr/);
  });
  it("snake_case dashboard keys: live quote shape renders, never throws", () => {
    // Live /admin/api/tokens ships start_hour_utc/end_hour_utc/regular_price
    // (2026-09-18: camelCase-only read threw RangeError mid-render, freezing
    // the Usage Accounts/Models tabs on "Loading…").
    const fb = {
      prices: { "deepseek/deepseek-v4-flash": 10 },
      off_peak: {
        "deepseek/deepseek-v4-flash": {
          start_hour_utc: 22,
          end_hour_utc: 6,
          price: 10,
          regular_price: 15,
        },
      },
    };
    const copy = offPeakCopy(fb, "deepseek/deepseek-v4-flash", {
      now: at("2026-09-18T23:00:00Z"),
      timeZone: "UTC",
    });
    assert.equal(copy.active, true);
    assert.match(copy.detail, /normally 15\/hr/);
  });
});

describe("formatFreebucks grouping", () => {
  it("groups thousands", () => {
    assert.equal(formatFreebucks(1234), (1234).toLocaleString());
    assert.match(formatFreebucks(1234567), /1.234.567|1,234,567/);
  });
  it("clamps negatives to zero like upstream", () => {
    assert.equal(formatFreebucks(-5), "0");
  });
  it("rounds fractional units to integers like upstream", () => {
    assert.equal(formatFreebucks(1.5), "2");
    assert.equal(formatFreebucks(7.5), "8");
    assert.equal(formatFreebucks(2.5), "3");
  });
});

describe("isAbsoluteResetTimestamp", () => {
  it("accepts valid Z and numeric-offset instants", () => {
    assert.equal(isAbsoluteResetTimestamp("2026-09-22T07:00:00Z"), true);
    assert.equal(isAbsoluteResetTimestamp("2026-09-22T07:00:00+05:30"), true);
    assert.equal(isAbsoluteResetTimestamp("2026-09-22T07:00:00-0530"), true);
  });
  it("rejects local date-times and malformed stamps", () => {
    assert.equal(isAbsoluteResetTimestamp("2026-09-22T07:00:00"), false);
    assert.equal(isAbsoluteResetTimestamp("not a timestamp"), false);
    assert.equal(isAbsoluteResetTimestamp(""), false);
    assert.equal(isAbsoluteResetTimestamp(null), false);
  });
});

describe("freebucksResetLine (absolute instant vs vendor display string)", () => {
  const NOW = Date.parse("2026-09-20T07:00:00Z");
  const win = (extra) => ({
    resetAt: "",
    resetZone: null,
    resetAbsolute: false,
    ...extra,
  });

  it("display-only: preserves the vendor clock and source-zone label", () => {
    const line = freebucksResetLine(
      win({ resetAt: "15:04 Jan 2", resetZone: "UTC" }),
      NOW,
    );
    assert.equal(line.shape, "clock");
    assert.equal(line.clock, "15:04 Jan 2 (UTC)");
    assert.equal(line.browserClock, "");
    assert.equal(line.resetZone, "UTC");
  });
  it("absolute instant shows account and viewer clocks for the same instant", () => {
    const line = freebucksResetLine(
      win({
        resetAt: "2026-09-22T07:00:00Z",
        resetZone: "Asia/Tokyo",
        resetAbsolute: true,
      }),
      NOW,
      "America/Los_Angeles",
    );
    assert.equal(line.shape, "countdown");
    assert.equal(line.resetZone, "Asia/Tokyo");
    assert.equal(line.clock, "Sep 22, 04:00 PM (GMT+9)");
    assert.equal(line.browserClock, "Sep 22, 12:00 AM (GMT-7)");
    assert.notEqual(line.clock, line.browserClock);
  });
  it("absolute ahead counts down against its instant", () => {
    const twoDays = freebucksResetLine(
      win({
        resetAt: "2026-09-22T07:00:00Z",
        resetZone: "UTC",
        resetAbsolute: true,
      }),
      NOW,
      "UTC",
    );
    assert.equal(twoDays.shape, "countdown");
    assert.equal(twoDays.rel, "2d");
    assert.match(twoDays.clock, /^Sep 22, \d{2}:\d{2} [AP]M \(.+\)$/);

    const fiveHours = freebucksResetLine(
      win({ resetAt: "2026-09-20T12:32:00Z", resetAbsolute: true }),
      NOW,
    );
    assert.equal(fiveHours.rel, "5h 32m");
  });
  it("no stamp at all renders nothing", () => {
    assert.deepEqual(freebucksResetLine(win({}), NOW), {
      shape: "none",
      rel: "",
      clock: "",
      browserClock: "",
      resetZone: "",
    });
  });
});

describe("streakBonusNote (bonus branches only with a value present)", () => {
  it("7+ days: '+N Freebucks every Pacific day' perk line", () => {
    assert.equal(
      streakBonusNote({ streak: 7, freebucks_daily_bonus: 3 }),
      "🎁 Streak perk: +3 Freebucks every Pacific day",
    );
  });
  it("null on older data: absent bonus keeps the session copy", () => {
    assert.equal(streakBonusNote({ streak: 9 }), null);
    assert.equal(
      streakBonusNote({ streak: 9, freebucks_daily_bonus: null }),
      null,
    );
  });
});

describe("freebucksDisplayModel (allowances card, one figure per fact)", () => {
  const NOW = Date.parse("2026-09-23T12:00:00Z");
  // The served daily pool both live accounts carried on 2026-09-23.
  const DAILY = {
    limit: 25,
    spent: 10,
    remaining: 15,
    percent_used: 40,
    reset_at_utc: "2026-09-24T00:00:00Z",
    reset_time_zone: "UTC",
  };
  // Live pair: the primary account 40 = 15 daily + 25 wallet; the second
  // 30 = 15 daily + 15 wallet — the streak perk's 15/day is already inside
  // the wallet figure, so the daily limit stays at the server's 25.
  const PRIMARY = {
    streak: 8,
    freebucks_daily_bonus: 15,
    freebucks: { balance: 40, daily: DAILY, wallet: { balance: 25 } },
  };
  const SECOND = {
    streak: 7,
    freebucks_daily_bonus: 15,
    freebucks: { balance: 30, daily: DAILY, wallet: { balance: 15 } },
  };

  it("primary: spendable 40 = 15 daily + 25 wallet", () => {
    const m = freebucksDisplayModel(PRIMARY, NOW);
    assert.equal(m.spendable, 40);
    assert.equal(m.dailyLeft, 15);
    assert.equal(m.dailyLimit, 25);
    assert.equal(m.dailySpent, 10);
    assert.equal(m.dailyPct, 40);
    assert.equal(m.wallet, 25);
    assert.equal(m.decomposition, "15 daily + 25 wallet");
  });
  it("drops the decomposition when the served figures do not add up", () => {
    // Spendable includes a bucket this card cannot name (claimable grants are
    // excluded from spendable) — state the total, invent nothing.
    const diverging = {
      freebucks: { balance: 40, daily: DAILY, wallet: { balance: 20 } },
    };
    const m = freebucksDisplayModel(diverging, NOW);
    assert.equal(m.spendable, 40);
    assert.equal(m.decomposition, null);
  });
  it("no freebucks block at all renders nothing (older payloads)", () => {
    assert.equal(freebucksDisplayModel({ streak: 4 }, NOW), null);
    assert.equal(freebucksDisplayModel(null, NOW), null);
  });
  it("an invalid authoritative reset_at_utc falls back to the legacy display stamp", () => {
    const m = freebucksDisplayModel(
      {
        freebucks: {
          daily: {
            reset_at_utc: "2026-09-24T00:00:00",
            reset_at: "15:04 Jan 2",
            reset_time_zone: "Asia/Jakarta",
          },
        },
      },
      NOW,
    );
    assert.equal(m.resetLine.shape, "clock");
    assert.ok(m.resetLine.clock.startsWith("15:04 Jan 2 ("));
    assert.equal(m.resetLine.resetZone, "Asia/Jakarta");
    assert.equal(m.resetLine.browserClock, "");
    assert.equal(m.resetLine.rel, "");
  });
  it("daily reset line: absolute instant counts down in the reset zone", () => {
    const { resetLine } = freebucksDisplayModel(PRIMARY, NOW);
    assert.equal(resetLine.shape, "countdown");
    assert.equal(resetLine.rel, "12h 0m");
    assert.match(resetLine.clock, /^Sep 24, 12:00 AM \(.+\)$/);
  });
  it("perk note: the vendor copy verbatim, only with a positive bonus", () => {
    assert.equal(
      freebucksDisplayModel(PRIMARY, NOW).perkNote,
      "🎁 Streak perk: +15 Freebucks every Pacific day",
    );
    // Below the week the vendor unlock countdown rides the same note.
    const early = { ...SECOND, streak: 3 };
    assert.equal(
      freebucksDisplayModel(early, NOW).perkNote,
      "🎁 4 more days to unlock +15 Freebucks every Pacific day",
    );
    // No bonus on the meter (or a session-only bonus): nothing lands on the
    // wallet line at all.
    assert.equal(
      freebucksDisplayModel({ freebucks: PRIMARY.freebucks }, NOW).perkNote,
      null,
    );
    assert.equal(
      freebucksDisplayModel({ ...PRIMARY, freebucks_daily_bonus: 0 }, NOW)
        .perkNote,
      null,
    );
  });
});
