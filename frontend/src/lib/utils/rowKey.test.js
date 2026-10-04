import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { rowKey } from "./rowKey.js";

// LB-8: (t.account_id || t.email || t.index) ?? fallback treats the valid
// index 0 as falsy through `||`, and lets an empty-string index through
// `??` as a real key (every identity-less row collides onto "").
// Red run (pre-fix) fails the empty-index and numeric-zero-identity cases:
//   node --test src/lib/utils/rowKey.test.js  (with rowKey.js stashed)
// Green run: same command on this tree.
describe("rowKey (LB-8 stable row identity)", () => {
  it("keeps the valid index 0 instead of falling back", () => {
    assert.equal(rowKey({ index: 0 }, -1), 0);
    assert.equal(rowKey({ account_id: "", email: "", index: 0 }, -1), 0);
    assert.equal(rowKey({ index: 0 }, 99), 0);
  });

  it("treats empty strings as absent, not as keys", () => {
    // Pre-fix: (undefined || undefined || "") ?? -1 === "" (collides).
    assert.equal(rowKey({ index: "" }, -1), -1);
    assert.equal(rowKey({ account_id: "", email: "", index: "" }, -1), -1);
    assert.equal(rowKey({ account_id: "", email: "" }, "fb"), "fb");
  });

  it("prefers account_id, then email, then index", () => {
    assert.equal(
      rowKey({ account_id: "acct-1", email: "a@x", index: 0 }, -1),
      "acct-1",
    );
    assert.equal(rowKey({ account_id: "", email: "b@x", index: 0 }, -1), "b@x");
    assert.equal(rowKey({ index: 7 }, -1), 7);
  });

  it("keeps numeric-zero identities instead of skipping them", () => {
    // Pre-fix: (0 || "b@x" || 5) === "b@x" (valid id 0 skipped).
    assert.equal(rowKey({ account_id: 0, email: "b@x", index: 5 }, -1), 0);
  });

  it("returns the fallback for null, non-objects, and identity-less rows", () => {
    assert.equal(rowKey(null, -1), -1);
    assert.equal(rowKey("x", "fb"), "fb");
    assert.equal(rowKey({}, -1), -1);
    assert.equal(rowKey({ account_id: undefined, email: undefined }, -1), -1);
  });

  it("pins the quarantine-reorder contract: live row 0 keys onto its account, not its position", () => {
    // Survivors reindex when quarantined seats leave (positions move, stable
    // ids do not). The merge must key the live row onto the static row with
    // the same account — never onto whatever static row sits at index 0.
    const staticByKey = {};
    for (const t of [
      { index: 0, account_id: "dead-quarantined", email: "dead@x" },
      { index: 1, account_id: "hermes-3", email: "hermes@x" },
    ]) {
      staticByKey[rowKey(t, -1)] = t.email;
    }
    const liveRow0 = { index: 0, account_id: "hermes-3", email: "hermes@x" };
    assert.equal(staticByKey[rowKey(liveRow0, liveRow0.index)], "hermes@x");
  });
});
