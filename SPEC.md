# Drouter specification

## Scope and status

Drouter serves one owner and multiple autonomous agents on a VPS. The owner manages cloud providers, credentials, models, routing and spending through a simple web interface. Clients use the OpenAI API format. Local inference, Claude Code integration, team administration and customer billing are outside scope.

The Go gateway implements the contract below for a single process on Linux or macOS. Provider and client integrations still require live verification. [PLAN.md](PLAN.md) tracks implementation and verification.

## Providers, keys and agents

A **provider** has a name, stable short name, base URL, enabled state and supported APIs. The setup form also accepts a custom OpenAI-compatible provider. Discover models where supported and allow manual registration. The connection test distinguishes access denial from a missing or unsupported catalog. A public model list does not establish inference permission. There is no automatic billable test.

A **provider key** belongs to one provider. Give it a label, allowed tiers, priority, enabled state and, where applicable, a shared quota group. A **model listing** maps an exact upstream ID to a provider, model version, tier, capabilities, context and output limits, price source and visibility. Two tiers are sufficient, `free` and `paid`. Use tags such as coding, reasoning, vision or fast for other distinctions.

Each provider, including OpenRouter, accepts multiple keys per tier without a fixed key count. New keys default to Free. Only keys explicitly marked Paid or Free + Paid may serve paid listings. For the owner's current OpenRouter account, grant paid permission only to the one key with paid access. Multiple eligible keys produce a single listing. Keys sharing an account or project quota respect the same cooldown where that limit applies. [OpenRouter documents the scope of its limits and key usage data](https://openrouter.ai/docs/api_reference/limits).

An **agent** has a named profile and a revocable Drouter key. Store its provider, model and tier permissions, default route, exhaustion policy, budget and request limits. The eligible choices are the intersection of agent permissions, selected route, model capabilities, key permissions and remaining capacity. Enforce authorization on every request, including direct IDs and cached selections.

### Provider credential transfer

Owners may export all providers or one selected provider with its keys. The dashboard downloads an encrypted `.drouter` file and shows a separate, randomly generated 256-bit transfer code. Use AES-256-GCM with a random nonce and the version header as authenticated data. The transfer code is independent of both installations' master and owner keys. A file and its code can be reused. The payload contains only provider and key records.

Import requires owner authentication. Validate the file and revision before applying anything. Show a redacted preview first. Add missing providers and keys, keep existing provider settings and replace matching keys only on explicit request. Reject provider endpoint or preset mismatches and attempts to move a key ID between providers. A repeated import with identical records makes no changes. Preserve local agent credentials, budgets, models, routes and accounting. Reset credential errors and response pins only for rotated secrets. The transfer is manual and never propagates deletions.

### Imported token limits

Read `context_length` and `top_provider.max_completion_tokens` when creating an import suggestion. Cap the output suggestion at the context window. If the completion limit is missing or nonpositive, suggest up to 8,192 tokens when the context is known. Leave unknown fields blank for manual entry. The dashboard validates the two integer limits and the selected protocols before saving. The server validates those fields independently, including for disabled listings. Price refreshes preserve the owner's configured limits.

## Model selection and discovery

Use `<Model>-<Provider>:<tier>` as the canonical provider-specific name. Preserve model versions and use stable provider labels such as `OpenRouter`, `TokenHarbor`, `DeepSeek`, `Alibaba` and `NVIDIA`. Allow custom aliases, including `DeepSeek:DeepSeek:paid`. Resolve IDs using a stored mapping so punctuation in a model name cannot change permissions. Reject collisions. A catalog refresh must not silently reassign an existing name.

| Example request | Allowed choices |
| --- | --- |
| `DeepSeek-OpenRouter:free` | The configured free model on OpenRouter, rotating eligible keys only |
| `DeepSeek-DeepSeek:paid` | The configured paid model on DeepSeek, subject to permission and budget |
| `<provider>/<upstream-id>` | One registered upstream ID with the same access checks as its alias |
| `DeepSeek-V4-Flash:free` | Equivalent versions explicitly grouped across free providers |
| `Coding:free`, `Reasoning:paid`, `Fast:free` | Owner-defined lists of compatible models within the named tier |
| `Auto` | The agent's configured priorities and fallback policy |

Examples are illustrative. A short family name must map to a specific version or an intentional route. Do not infer equivalence from similar names. Only Drouter's public ID goes to the client. Send the mapped upstream ID and the selected provider credential to the provider.

### Client contract

- `GET /v1/models` authenticates the agent and returns its visible, permitted IDs in the OpenAI list format. Omit disabled, unapproved and inaccessible listings. Transient cooldowns leave names stable. Show live availability in the dashboard.
- `POST /v1/chat/completions` and `POST /v1/responses` support native forwarding, including streaming, tool calls and tool results. Match the request to a compatible endpoint. Reject unsupported features clearly before dispatch. Keep stateful continuations on the originating upstream. [Codex requires the Responses protocol](https://developers.openai.com/codex/config-reference/).
- `GET /health` reports readiness without secrets or provider inventory.

Example response for a free-only agent with two published choices

~~~json
{
  "object": "list",
  "data": [
    {"id": "DeepSeek-OpenRouter:free", "object": "model", "created": 1700000000, "owned_by": "drouter"},
    {"id": "Coding:free", "object": "model", "created": 1700000000, "owned_by": "drouter"}
  ]
}
~~~

In [OpenCode versions with gateway discovery](https://opencode.ai/docs/providers/#gateway-model-discovery), configure one provider and let it read the agent's catalog. This example assumes the same VPS and an environment variable containing the agent key.

~~~json
{
  "providers": {
    "drouter": {
      "name": "Drouter",
      "env": ["DROUTER_API_KEY"],
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": {"baseURL": "http://127.0.0.1:8080/v1"},
      "discovery": {"format": "openai"}
    }
  }
}
~~~

Offer a static export for clients without discovery. Replace `discovery` with an explicit `models` map built from the same filtered list. Include the configured limits and tool support. The static export includes routes with a Chat Completions candidate. Keep the environment reference and omit secrets. Verify against OpenCode v2.3.0 before relying on automatic discovery there.

## Routing and recovery

New agents default to `free-only`. The owner can select `free-first` for authorized paid fallback or `paid-only` for a dedicated paid workload. Keep paid access disabled until the owner sets spending limits. An explicit selection that conflicts with the policy fails before any upstream call.

1. Authenticate the agent and resolve its requested ID. Match protocol, tools, streaming, modalities and context requirements. Pin Responses continuations by agent and previous response ID to their original model and key. Chat Completions has no session affinity.
2. Apply the requested tier and agent permissions. A `:free` selection excludes billable models, add-ons and paid upstream fallbacks. A `:paid` selection requires paid access. Neither suffix allows a tier change.
3. Select healthy candidates in priority order. Rotate equally ranked keys round robin. Respect shared quotas, request and token rates, concurrency limits and maximum output tokens.
4. Check and reserve funds before any paid dispatch. Limit each upstream call to 150 seconds and each request to three dispatches. Record each attempt and its outcome.
5. When free options run out, follow the agent's policy. Default to a retryable error with a retry hint when known. If all candidates are cooling down, an agent can wait up to 60 seconds for a known reset. Only an unpinned route such as `Auto` may fall back to paid, with explicit permission and available budget.

| Condition | Action |
| --- | --- |
| Upstream rejects a credential | Mark the affected key invalid and alert the owner. Distinguish account restrictions from bad credentials. |
| Rate limit or exhausted quota | Respect retry and reset hints at the reported scope. Persist cooldowns and known reset times across restarts. |
| Temporary upstream failure | Try another eligible candidate only when replay is safe. Stop after the configured bound. |
| Invalid request or unsupported feature | Return an actionable OpenAI-style error without rotating keys. |
| Partial stream or uncertain execution | Do not replay delivered output or duplicate potentially billable work. Record unresolved usage. |

Show ready, cooling down, invalid and disabled states. Treat exhaustion as a cooldown. Replace a rejected credential to clear its invalid state. Manual disablement survives restarts.

### Request complexity

A Smart route is an opt-in ordered list from lightest to strongest. Reverse the model order within each tier for vision, high or xhigh reasoning, at least 8 KiB of raw JSON or at least 2,048 explicit output tokens. Preserve per-model key priorities, original continuation pins, agent permissions and tier order. Log only the decision label alongside the chosen target.

### Monitoring and discovery

Use the retained attempts as the data source for the [usage breakdown](README.md#phase-6--usage-analytics). Record provider and execution outcome at dispatch and completion independently of financial reconciliation. Check only the [documented provider endpoints](README.md#phase-7--provider-balances) while the owner requests balance monitoring. Missing responses convey no spending authority.

Discover model metadata on startup, after configuration changes for uncached providers, and at six-hour intervals. Select one healthy key per enabled provider and retain only the latest successful suggestions in memory. Invalidate suggestions after provider changes or rotation of the source key. Only the owner can view them. Imported listings start disabled. Keep configured capabilities and limits under owner control and never use a client-supplied automatic price.

## Pricing and spending

Treat pricing, account entitlements and key permissions as separate inputs. A free trial that can automatically convert to paid service is unsafe for a free-only route. Require verified zero-cost behavior for all reachable options. An unknown rate stays unclassified and unavailable for automatic routing until verified.

| Provider | Source and constraints |
| --- | --- |
| OpenRouter | Import [catalog prices](https://openrouter.ai/docs/guides/overview/models) and exact [free variants](https://openrouter.ai/docs/guides/routing/model-variants/free). Reconcile with [reported request costs](https://openrouter.ai/docs/cookbook/administration/usage-accounting). |
| Token Harbor | Inspect authenticated [model metadata and plan coverage](https://tokenharbor.ai/docs/api/models). Verify which rates are exposed. Use published prices and applicable markup where needed. |
| DeepSeek API | Match [model metadata](https://api-docs.deepseek.com/api/list-models/) to the [price table](https://api-docs.deepseek.com/quick_start/pricing/). Account for cache hits, misses and time-dependent rates. |
| Alibaba Cloud Model Studio | Match the [deployment region](https://www.alibabacloud.com/help/en/model-studio/regions/), model, context band, cache and billing mode to [published rates](https://www.alibabacloud.com/help/en/model-studio/model-pricing). Track expiring quotas separately. |
| NVIDIA NIM | Verify the hosted account's [access conditions](https://docs.api.nvidia.com/nim/docs/run-anywhere) and quota. Confirm permitted use before enabling unattended traffic. |

The provider presets include [Alibaba Cloud Singapore](https://www.alibabacloud.com/help/en/model-studio/base-url) and [NVIDIA's hosted LLM endpoint](https://docs.api.nvidia.com/nim/reference/llm-apis). Verify the deployment scope, plan and actual upstream IDs for each account.

OpenRouter is the automated USD pricing source. Refresh registered models manually or every six hours and reject automatic prices after 24 hours. Price changes never change a listing's tier automatically. Unsupported fees require review. All other pricing is owner-maintained. A manual rate is an assertion about the upstream account, including whether requests can ever incur charges. Set an expiry for time-limited entitlements. The gateway cannot detect every provider-side change.

Model rates use USD per million tokens. Each logged attempt retains its effective rates. Optional time and context bands reduce estimates while the base rates determine the reservation ceiling. See [pricing and budgets](README.md#pricing-and-budgets) for the band schema and limitations.

Use per-agent daily and monthly limits plus a global paid-traffic switch. Reserve a conservative upper bound atomically before each paid attempt, including concurrent requests. Block budgeted dispatch when a safe bound is unavailable. Reconcile reported charges with reservations, label estimates separately and retain unresolved reservations until reconciled. Provide controls to pause all agents and resume them without changing their permissions.

## Private dashboard and deployment

| Page | Owner actions |
| --- | --- |
| Overview | Compare retained usage, latency, failures, tokens, spend and holds. Check provider health. Pause traffic or disable paid calls. |
| Providers | Add an endpoint and select its card to manage only its keys. Set tiers and quota groups, inspect health, test access and sync models per key. Monitor supported balances. Export and import encrypted credentials. |
| Models | Sync, filter, compare equivalent offerings by price and latency, override rates and publish IDs. |
| Routes | Build ordered or smart routes. Configure capabilities on Models. |
| Agents | Issue or revoke keys, edit budgets and exhaustion policies, preview the agent's list and export client settings. |
| Logs | Inspect time, agent, selected route, provider, key label, attempts, error, tokens and cost without logging secrets or prompt and response bodies by default. |

The implementation uses one Go binary, `net/http` and embedded HTML, CSS and JavaScript. One writer holds a file lock. An AES-256-GCM encrypted snapshot stores configuration, accounting, response pins and up to 500 recent attempts plus outstanding holds. This keeps the personal deployment dependency-free. Revisit SQLite if write volume warrants it. Keep runtime data and the encryption key outside the repository. Encrypt provider secrets, store hashes of agent keys and show new agent keys once. Use separate owner authentication. Bind the agent API and private dashboard to separate loopback ports, 8080 and 8081. Use a private tunnel or VPN for administration and HTTPS for a remotely exposed API. See [OWASP management endpoint guidance](https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html#management-endpoints).

## Distribution

The canonical public repository is [haidaralif-24/Drouter](https://github.com/haidaralif-24/Drouter). The [release workflow](.github/workflows/release.yml) checks main, pull requests and version tags. Only a stable `vMAJOR.MINOR.PATCH` tag may publish an existing Git revision. The release contains four versioned executables for Linux and macOS on AMD64 and ARM64, a version-pinned installer, a systemd unit and SHA-256 checksums. No release job connects to a VPS.

A user install places one executable in `$HOME/.local/bin` by default. The optional Linux systemd install is a separate owner action. It keeps credentials and gateway state across upgrades. Verification covers downloaded assets against the matching release manifest. That manifest does not independently authenticate the publisher.

## Acceptance criteria

- **AC-01** — With no arguments, print exactly one line containing `Hello, drouter!` and exit with status 0. Use `init` for secrets and `serve` for the gateway.
- **AC-02** — A named agent sees only its permitted models through authenticated discovery. Revocation blocks listing and invocation, including cached or guessed IDs.
- **AC-03** — Configure the five target providers and a custom endpoint, multiple keys, tier permissions and shared quotas. Rotate only between keys eligible for the requested provider and tier, including multiple paid OpenRouter keys. Import provider output limits without overwriting saved limits during sync.
- **AC-04** — Resolve explicit, direct, pooled and virtual names without collisions. Changing a public ID cannot bypass a provider, model or tier restriction.
- **AC-05** — Forward native Chat Completions and Responses requests with correct IDs, streaming and tool round trips. Reject incompatible calls and preserve stateful continuations.
- **AC-06** — Demonstrate key rotation, bounded retries, durable cooldowns, shared exhaustion and per-agent stop, wait or authorized fallback. Never charge a free selection or replay partial output.
- **AC-07** — Sync and compare provider-specific rates with manual overrides and history. Missing prices, expired allowances and price changes cannot create billable free routes.
- **AC-08** — Concurrent paid attempts respect budgets, unresolved usage and emergency switches. Distinguish estimated costs from provider-confirmed charges.
- **AC-09** — The owner can manage all six pages and export an agent-specific OpenCode configuration. Keep key creation and actions scoped to the selected provider. Identify invalid model limits and missing protocols separately. Verify both discovery and static configuration paths with compatible clients.
- **AC-10** — A restart preserves configuration and accounting. Verify private administration, authenticated API access, secret protection, redacted logs and a minimal health response.
- **AC-11** — Publish the reviewed public source to `origin/main`. Version tags trigger testing and release builds. Each executable reports its release tag with `--version`. Check the installer version against the same tag before publication.
- **AC-12** — Install the correct architecture, reject missing or incorrect checksums before replacing a binary, preserve existing secrets and leave service activation to the owner.
- **AC-13** — Transfer provider keys between installations with independent master keys. Verify scoped exports, redacted previews, default preservation, explicit updates, restart persistence and safe rejection of invalid files, stale revisions and conflicts.
- **AC-14** — Smart routes prefer stronger models for demanding requests, only within each eligible tier. Preserve direct selections, protocol checks, rotation, continuation pins and budgets. Show the decision in Logs.
- **AC-15** — Aggregate retained attempts by provider, model or agent and time window. Track failures independently of billing. Separate estimated and settled spend from outstanding reservations. Never retain prompts for analytics.
- **AC-16** — Show account, key and allowance figures separately. Use owner-only read requests to supported provider endpoints. Never infer spending authorization from a balance.
- **AC-17** — Discover listings without automatic publication. Preserve owner choices, verified pricing rules and the last successful suggestions on scheduled errors. Reject stale responses after key or provider changes.
