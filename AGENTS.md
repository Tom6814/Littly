# Littly Agent Guide

## Project overview

Littly is a single continuous digital person, not a multi-bot chat platform. The active product line is v3 on the `Littly-Life` branch: one local-first runtime with traceable memory, real time, relationships, inner privacy, autonomous life rhythms, controlled action, and a clean domain core.

## Repository map

- `cmd/littly-v3/` — current local product entry point.
- `cmd/littly-v3-migrate/` — legacy-state migration dry-run/import tool.
- `internal/littly/` — v3 domain and runtime implementation.
- `littly-ui/` — current Vue web interface.
- `SPEC.md` — normative product and architecture specification.
- `docs/v3/` — current v3 documentation, ADRs, and acceptance matrix.

## Required verification

For backend changes run:

```bash
GOTOOLCHAIN=local go test ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq -count=1
GOTOOLCHAIN=local go vet ./internal/littly/... ./cmd/littly-v3 ./cmd/littly-v3-migrate ./plugins/... ./cmd/littly-channel-fake ./cmd/littly-channel-wechat ./cmd/littly-channel-qq
```

For frontend changes run:

```bash
cd littly-ui
pnpm install --frozen-lockfile
pnpm build
```

PostgreSQL contract tests are gated by `LITTLY_TEST_POSTGRES_DSN`. Real-model tests are opt-in and must never print or commit API keys. UI-visible changes should be exercised in a browser when practical.

## Architecture rules

- `SPEC.md` is normative. Update it in the same change when specified behavior changes.
- Preserve the dependency direction: `server → life/brain/tools → memory/persona/social → store → kernel`.
- `kernel` must not depend on other Littly packages.
- Conversation fast path and life slow loop must remain separate.
- APPRAISE must not call a model.
- SourceEvent history is append-only; use revisions and tombstones rather than destructive edits.
- Identity Profile, Identity Seed, and SELF are separate objects and must not overwrite one another.
- Reasoning traces are controlled observability evidence, not life memory.
- Do not introduce a multi-bot platform runtime, host-controlled adapter layer, or unrelated legacy infrastructure into the current tree.
- Do not commit credentials, local data directories, generated frontend output, or trace databases.

## Commit style

Use focused commits with scope prefixes such as `server:`, `brain:`, `store:`, `ui:`, `docs:`, or `ci:`. Do not rewrite published branch history unless the user explicitly asks for that after understanding the consequences.
