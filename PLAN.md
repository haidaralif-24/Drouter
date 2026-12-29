# Drouter development plan

The gateway and distribution tooling are implemented. This is the shared verification record for the [acceptance criteria](SPEC.md#acceptance-criteria). Checked tasks have offline evidence. The owner will deploy to the VPS.

## v0.2.0 · Personal gateway improvements

Each phase has a Git checkpoint named `phase-N-v0.2.0`. Install the combined `v0.2.0` release once. The owner handles VPS deployment.

- [x] **Phase 5 · AC-14** — Enable opt-in complexity routing within each permitted tier. Preserve fixed routes, pinned continuations and paid gates.
- [x] **Phase 6 · AC-15** — Compare attempts, errors, tokens, latency, spend and holds across models, providers and agents.
- [x] **Phase 7 · AC-16** — Display provider-reported balances and allowances without exposing keys or assuming unsupported providers are free.
- [x] **Phase 8 · AC-17** — Refresh available models and metadata automatically. Require review before publishing new listings.

## v0.1.3 · Credential transfer

- [x] **AC-09** — Exercise selected-provider and all-provider downloads, copy, preview, skip and replace on two isolated installations in Chromium.
- [x] **AC-10** — Confirm owner isolation, redaction, independent master keys, persistence and preservation of local agent access and spending.
- [x] **AC-13** — Test encrypted transfer, duplicate and rotated keys, conflicts, invalid files, wrong codes and stale revisions in [credentials_test.go](credentials_test.go).

## v0.1.2 · Provider keys

- [x] **AC-03** — Reproduce the second paid OpenRouter key rejection. Test free and paid rotation, provider isolation and free-only agent restrictions.
- [x] **AC-09** — Verify provider cards, key creation, tier edits, sync and test selection, redaction and deletion with interleaved providers in Chromium on desktop and mobile layouts.
- [x] **AC-11** — Display the release tag in the workflow run name and check the packaged installer and executable against the tag.

## v0.1.1 · Model import

- [x] **AC-03** — Reproduce the zero output limit on the Flint fixture. Test advertised limits, fallback values, context bounds and preservation of an edited cap on sync.
- [x] **AC-09** — Verify the field-specific errors and the import, save, sync and enable flow in Chromium against an isolated provider fixture.

## Phase 1 · Model selection

- [x] **AC-01** — Preserve the starter greeting with no arguments.
- [x] **AC-02** — Verify distinct catalogs for two agents, guessed IDs, disabled agents, issued keys and revocation.
- [x] **AC-03** — Model multiple keys, allowed tiers, shared quotas and an OpenRouter account with one paid-capable key. Test preset and custom catalog handling with simulated providers.
- [x] **AC-04** — Resolve aliases, direct IDs and pooled routes. Reject ambiguous IDs, hidden models and conflicting tier suffixes.
- [x] **AC-09** — Generate a static OpenCode configuration from agent permissions. Verify that hidden models and credentials stay out of the export.
- [ ] Confirm live model selection in OpenCode v2.3.0 with the export and in a discovery-capable client. Confirm the public request ID survives a tool round trip.

## Phase 2 · Routing and persistence

- [x] **AC-05** — Exercise native Chat Completions, Responses, tool calls, continuations and streams against fake transports.
- [x] **AC-06** — Test round robin, cancellation while waiting, cooldown recovery, credential rejection, shared exhaustion, authorized fallback and no replay after partial output.
- [x] **AC-10** — Test owner isolation, encrypted state, wrong-key rejection, backup restoration, retained cooldowns and unresolved charges after restart.

## Phase 3 · Pricing and spending

- [x] **AC-07** — Test OpenRouter unit conversion, manual overrides, expiry, missing automatic rates, price changes and time, context and cache discounts.
- [x] **AC-08** — Race concurrent paid calls against a single budget. Check monthly rollover, holds, manual reconciliation, pause and paid-disable controls.
- [ ] Validate live catalogs and account entitlements. Token Harbor, DeepSeek API, Alibaba Cloud, NVIDIA NIM and custom providers currently require owner-verified rates. Add automatic imports only for verified machine-readable schemas.

## Phase 4 · Dashboard and operations

- [x] **AC-09** — Exercise dashboard logic against in-memory Go handlers for provider, key, model, route and agent creation, all six views, export and revocation.
- [x] **AC-10** — Build the Linux executable and provide a systemd unit, SSH tunnel, backup and recovery instructions. Review the first-publication file list and exclude local tools and secrets.
- [x] **AC-10** — Smoke-test the macOS ARM64 release build twice on loopback with temporary credentials, readiness, static dashboard assets and access checks.
- [ ] Verify the browser layout and real client workflows with the intended account settings.
- [ ] **Owner deployment** — Install on the VPS, confirm private dashboard access, check service restarts and verify provider-specific limits before enabling paid traffic.

## GitHub and installation

- [x] **AC-11** — Create the public [Drouter repository](https://github.com/haidaralif-24/Drouter) with GitHub CLI, configure `origin` and add checks and tag-based publishing.
- [x] **AC-12** — Verify user installation, pinned downloads, checksum rejection and simulated systemd upgrades with [the installer tests](scripts/test-install.sh).
- For every release, check the [workflow results](https://github.com/haidaralif-24/Drouter/actions/workflows/release.yml), compare the tag and main revision, verify all seven assets and smoke-test installation in a clean directory.

## Evidence and future work

The offline suite includes [gateway tests](gateway_test.go), [smart routing](smart_test.go), [analytics](scripts/analytics.test.mjs), [balances](balance_test.go) and [catalog discovery](discovery_test.go). Run the [verification commands](README.md#verification) after changes. No live provider credentials are needed. Keep billable tests opt-in.

Later options include weighted or latency-based routing, asynchronous queues, scheduled paid access, notifications, configuration import, embeddings and limited protocol translation. Reconsider SQLite if the encrypted snapshot becomes a throughput limit. Ask before adding any dependencies.
