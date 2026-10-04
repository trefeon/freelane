// "Next account" hint: the head-of-walk lane, computed by the gateway
// (GET /admin/api/pool/next-account?model=, backend/internal/pool/next_account.go).
//
// Replaces the deleted predictNextAccount mirror, which reimplemented spill
// order eligibility minus the Freebucks caps the card cannot see. The server
// answer is {ok, index, email, warm, pinned_model, model}; ok:false (or any
// fetch failure, e.g. old gateways) means no lane can be named and the caller
// renders the rule text without a name — never a guess.
import { fetchAPI } from "../api/client.js";
import { adminApi } from "../api/paths.js";

/**
 * @param {string|null|undefined} model - "" = any-model; null/undefined = ambiguous, no fetch
 * @returns {Promise<{index:number,email:string,warm:boolean,pinnedModel:string}|null>}
 */
export async function fetchNextAccount(model) {
  if (model === null || model === undefined) return null;
  try {
    const res = await fetchAPI(
      `${adminApi.nextAccount}?model=${encodeURIComponent(model)}`,
    );
    if (!res || res.ok === false) return null;
    if (!Number.isFinite(res.index)) return null;
    const pin =
      typeof res.pinned_model === "string"
        ? res.pinned_model
        : typeof res.pinnedModel === "string"
          ? res.pinnedModel
          : "";
    return {
      index: res.index,
      email: typeof res.email === "string" ? res.email : "",
      warm: res.warm === true,
      pinnedModel: pin,
    };
  } catch {
    return null;
  }
}
