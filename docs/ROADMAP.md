# ROADMAP — the freelane project

Owner-set direction (2026-10-16). This file is the canonical statement of
where freelane is going. Every other document describes only what exists and
marks anything else as planned.

## The goal

**freelane is the free-AI gateway**: anyone points an OpenAI- or
Anthropic-shaped client at it and gets free models — no account, no sign-up,
no API key. Its catalog comes from keyless upstream **lanes** whose specs are
measured by probe, never copied from a listing.

## Milestones

| # | Milestone | State |
|---|---|---|
| M1 | **Free models over keyless lanes.** The gateway serves a measured catalog of free models; one lane lands per iteration, and a lane is an alternative, never a fallback. | **In progress — partially shipped.** Five lanes live: Kilo Gateway (`backend/internal/lanes/kilo.go`), OVHcloud AI Endpoints (`ovh.go`), FLM (`flm.go`), APIsFreeLLM (`apiaifree.go`), and Pollinations Classic (`pollinations.go`). The candidate queue lives in the local dev trail (`devdocs/plans/keyless-lanes/QUEUE.md`); the dated survey is `docs/FREE-ENDPOINTS.md`. |
| M2 | **Free AI gateway + relay.** Adopt the sibling **freeflow** project: the gateway grows a relay layer, and users can **borrow relay** capacity — traffic leaves through relays contributed and shared by the community instead of one fixed egress. | **Planned.** No relay code exists in this tree. |
| M3 | **Payments.** Adopt the tréfeon payment gateway (**pg**) for paid capacity on top of the free tier. | **Planned — pg is not complete yet.** No payment path exists in this tree, and none may be scaffolded before the pg project reaches a usable state. |

## Docs discipline (binding for this repo)

- A doc may describe an M1 feature in the present tense only when the code for
  it exists; everything in M2/M3 is written as *planned*.
- Shipped and planned never share a sentence unless the distinction is
  explicit in it.
- Live figures (model ids, spec numbers, limits) live in the lane table and
  `/v1/models`, never pinned into prose.
