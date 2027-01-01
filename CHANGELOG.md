# Changelog

## Unreleased

- Licensed Drouter under the [MIT License](LICENSE).

## v0.2.0

### Added

- Phase 5 adds optional smart routes that choose model order by request complexity and show the reason in Logs.
- Phase 6 adds usage analytics by model, provider and agent. The dashboard footer shows the running version.
- Phase 7 adds read-only OpenRouter and DeepSeek balance checks and Token Harbor allowance monitoring.
- Phase 8 automatically checks enabled providers for available models and shows suggestions in Models. Only the owner can publish them.

Existing routes remain ordered. Upgrading starts background catalog checks on enabled providers with usable keys. Existing encrypted state is compatible. Older events lack provider attribution. Back up state before upgrading. Rolling back removes smart routing behavior.

## v0.1.3

### Added

- Export one provider or all providers and their API keys in an encrypted file with a separate transfer code.
- Preview imports, keep local keys by default and optionally replace matching keys. Transfers leave models, agents, budgets and gateway settings on each installation unchanged.
- Existing installations keep their current state format. Both dashboards need v0.1.3 or later to transfer credentials.

## v0.1.2

### Changed

- Open a provider card to manage its API keys. New keys have a suggested ID and default to Free. Existing keys retain their permissions and secrets without a migration.
- Allow multiple paid OpenRouter keys. Paid requests still require global permission, agent authorization and available budgets. Before rolling back to v0.1.1, reduce paid access to at most one OpenRouter key so configuration edits will still save.
- Show the version in release workflow runs and verify the installer version against the tag before publishing.

## v0.1.1

### Fixed

- Populate model imports with the provider's output limit and suggest a bounded fallback when only the context window is available.
- Identify invalid context windows, output limits and missing protocols individually. Prevent invalid model form submissions before saving.

## v0.1.0

### Added

- Preserved the original command-line greeting and added credential generation and gateway serving commands.
- Added per-agent discovery, explicit and pooled model selection, native Chat Completions and Responses forwarding, streaming, function calls and continuation routing.
- Added provider presets, custom HTTPS endpoints, key rotation, shared cooldowns and tier restrictions.
- Added OpenRouter price sync, owner-maintained rates, discount bands, budget reservations and usage reconciliation.
- Added an embedded six-page dashboard, static OpenCode export, encrypted state and offline regression tests.
- Added release builds for Linux and macOS on x86-64 and ARM64 with `drouter --version` and SHA-256 manifests.
- Added a GitHub Actions workflow for main and pull request checks and tagged releases.
- Added a user installer and optional Linux systemd setup that preserves credentials on upgrades.

### Documentation

- Documented setup, pricing limitations, provider references, backup and restore, owner-managed deployment and acceptance evidence.
