// Ported from the dsh-our-free-model channel pack (MIT © 2026 Jet, gitee.com/iJetLi/deepseek-harness-codearts) — vendored in dsh-our-free-model.
//
// Package channels is the account framework of the rewrite: account records,
// their persistence, per-vendor descriptors, account-pool selection and the
// provider/model enable/disable matrices. It is the contract the thirteen
// per-vendor channel ports fill in later slices — deliberately no auth flows,
// no HTTP transport and no gateway wiring live here.
//
// Source map (reference/dsh-our-free-model/vendor/channel-pack/src):
//
//   - types.ts:44-101 (ProviderAccountEntry) → Account
//   - channel-pack-store.ts:235 (sanitizeAccounts) → Account's JSON codec and
//     SanitizeAccounts
//   - channel-pack-store.ts:213/:156 (disabledModels / providerOrder) → State
//     decode
//   - channel-pack-store.ts:477-481 (FileStore.write, tmp+rename) → Store.write
//   - channel-pack-store.ts:545 (resolveChannelPackHome) → DefaultStateDir
//   - account-pool.ts:982-1007 (getAvailableAccount) → SelectAccounts
//   - account-pool.ts:1066-1103 (updateModelRateLimit) → SetModelRateLimit
//   - account-pool.ts:378/:399/:517/:481 + channel-pack-rpc.ts:3772
//     (setModelDisabled / setModelsDisabled / clearDisabledModels /
//     setAccountsEnabled / provider.setEnabled) → SetModelDisabled,
//     SetProviderEnabled
//   - product.ts and one *-product.ts per remaining vendor → Descriptor
//
// Documented deviations from the reference, all deliberate:
//
//  1. Go bools are not tri-state. The reference's "enabled/refreshable
//     defaults true unless exactly false" (channel-pack-store.ts:246-247) is
//     materialized in Account.UnmarshalJSON — only the literal JSON false
//     disables, anything else (absent, null, "false", 0) reads as enabled.
//     SanitizeAccounts therefore filters rows but does not re-derive Enabled.
//  2. Absent createdAt/expiresAt decode as 0 (unknown) instead of Date.now(),
//     so sanitizing stays pure and deterministic.
//  3. modelRateLimits drops non-numeric values at decode (the reference
//     passed dirty values through; every read site treats a non-number as
//     "no mark" anyway).
//  4. Descriptor.RotationLimit counts account *switches* (the numbers the
//     reference adapters actually loop over: MAX_ROTATE-1, quotaSwitchMax),
//     plus RotationUntilExhausted for buddy's exhaust-the-pool loop.
//  5. State carries no gatewayEnabled / loomyPermanentLocked: those reference
//     fields belong to relay/UI concerns outside this layer. Unknown document
//     keys are ignored on load and absent from the next write, because the
//     store is a whole-document replace — as the reference's was.
//  6. A corrupt state document makes OpenStore fail instead of the
//     reference's warn-and-start-empty: there is no logger here, and silently
//     overwriting a damaged account index on the next write would lose
//     accounts with zero diagnostics. Field-level dirt still sanitizes per
//     the reference.
//  7. Home resolution uses FREELANE_* env names and has no profile-context
//     rung — the Go host has no profiles; FREELANE_HOME replaces it.
//  8. State files are written 0600 and their directory 0700; the reference
//     relied on the ambient umask.
package channels
