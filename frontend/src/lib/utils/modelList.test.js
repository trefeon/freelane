import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { isListableModelRow } from "./modelList.js";

// Mirrors backend modelListable (served ids plus every row that carries a
// tier): the Models page must show exactly the /v1/models surface — 8 served
// + 4 tier rows — so pickers, API clients, and the dashboard never disagree.
describe("isListableModelRow (/v1/models parity)", () => {
  it("lists served rows", () => {
    assert.equal(
      isListableModelRow({ id: "mimo/mimo-v2.5", served: true }),
      true,
    );
  });

  it("lists legacy rows without a served flag", () => {
    assert.equal(isListableModelRow({ id: "mimo/mimo-v2.5" }), true);
  });

  it("lists unserved tier rows (paid plan, limited trial)", () => {
    assert.equal(
      isListableModelRow({
        id: "meta/muse-spark-1.3-contributor",
        served: false,
        tiers: ["full", "paid"],
      }),
      true,
    );
    assert.equal(
      isListableModelRow({
        id: "anthropic/claude-fable-5.1",
        served: false,
        tiers: ["offer"],
      }),
      true,
    );
  });

  it("hides withdrawn and unserved tierless rows", () => {
    assert.equal(
      isListableModelRow({
        id: "openai/gpt-5.6-luna",
        served: false,
        withdrawn: true,
      }),
      false,
    );
    assert.equal(
      isListableModelRow({
        id: "meta/muse-spark-1.2-contributor",
        served: false,
      }),
      false,
    );
    assert.equal(
      isListableModelRow({ id: "x/y", served: false, tiers: [] }),
      false,
    );
  });

  it("is null-safe", () => {
    assert.equal(isListableModelRow(null), false);
    assert.equal(isListableModelRow(undefined), false);
    assert.equal(isListableModelRow("mimo/mimo-v2.5"), false);
  });
});
