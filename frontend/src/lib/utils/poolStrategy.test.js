import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  detectStrategy,
  maxSpillAccounts,
  parseWaitSecs,
  queueDepth,
  queueWaitSecs,
  slotsPerAccount,
  thresholdSecs,
} from "./poolStrategy.js";
import {
  BOOT_QUEUE_DEFAULTS,
  configureQueueDefaults,
  getQueueDefaults,
  resetQueueDefaults,
} from "./poolStrategy.js";

// Contract sweep: parsePinEntries / distinctPinModels / predictNextAccount
// were deleted — the PIN list is canonicalized backend-side (pins/pins_error
// on the tokens payloads) and the next-account hint is served by GET
// /admin/api/pool/next-account. What stays is the badge math over
// gateway-owned defaults, plus the LB-11 misconfiguration guard.
//
// LB-11 revisited (CI e2e dashboard-settings.spec.ts:1107 is the binding contract):
// the loader discards unparseable db values and runs Balance defaults, so
// the badge MUST report the effective posture ("balance"), not "custom".
// Typo visibility belongs at settings write-time validation, not the badge.
// Green run: node --test src/lib/utils/poolStrategy.test.js
describe("detectStrategy (loader-faithful badge)", () => {
  const balance = {
    SLOTS_PER_ACCOUNT: "3",
    QUEUE_WAIT: "15s",
    QUEUE_DEPTH: "16",
    MAX_SPILL_ACCOUNTS: "0",
  };
  it("reports balance for unparseable QUEUE_WAIT the loader would discard", () => {
    assert.equal(detectStrategy({ ...balance, QUEUE_WAIT: "fast" }), "balance");
    assert.equal(detectStrategy({ ...balance, QUEUE_WAIT: "30 s" }), "balance");
  });

  it("keeps blank QUEUE_WAIT on the loader fallback (stock reads balance)", () => {
    assert.equal(detectStrategy({ ...balance, QUEUE_WAIT: "" }), "balance");
    assert.equal(
      detectStrategy({ ...balance, QUEUE_WAIT: undefined }),
      "balance",
    );
  });

  it("still classifies the named postures", () => {
    assert.equal(detectStrategy(balance), "balance");
    assert.equal(
      detectStrategy({
        SLOTS_PER_ACCOUNT: "3",
        QUEUE_WAIT: "60s",
        QUEUE_DEPTH: "32",
        MAX_SPILL_ACCOUNTS: "0",
      }),
      "masq",
    );
    assert.equal(
      detectStrategy({
        SLOTS_PER_ACCOUNT: "3",
        QUEUE_WAIT: "300s",
        QUEUE_DEPTH: "1024",
        MAX_SPILL_ACCOUNTS: "0",
      }),
      "drain",
    );
  });
});

describe("loader mirrors (gateway-owned defaults)", () => {
  it("honor the boot fallback when no server values are loaded", () => {
    resetQueueDefaults();
    assert.deepEqual(getQueueDefaults(), BOOT_QUEUE_DEFAULTS);
    assert.equal(queueWaitSecs(""), 30);
    assert.equal(queueWaitSecs("fast"), 30);
    assert.equal(queueDepth(""), 16);
    assert.equal(slotsPerAccount(""), 3);
    assert.equal(maxSpillAccounts(""), 0);
    assert.equal(thresholdSecs("15s"), 15);
  });

  it("take server values through the defs parameter", () => {
    const defs = configureQueueDefaults({
      queue_wait_secs: 45,
      queue_depth: 9,
      slots_per_account: 2,
      max_spill_accounts: 1,
      balance_min_secs: 10,
      balance_max_secs: 100,
    });
    assert.equal(queueWaitSecs("", defs), 45);
    assert.equal(queueDepth("", defs), 9);
    assert.equal(slotsPerAccount("", defs), 2);
    assert.equal(maxSpillAccounts("", defs), 1);
    assert.equal(thresholdSecs("15s", defs), 15);
    resetQueueDefaults();
  });

  it("parseWaitSecs stays the duration grammar (NaN only when unparseable)", () => {
    assert.equal(parseWaitSecs("1m30s"), 90);
    assert.ok(Number.isNaN(parseWaitSecs("fast")));
    assert.ok(Number.isNaN(parseWaitSecs("")));
  });
});
