# Console compatibility implementation status

Status: **partial**. This is a finite implementation and verification inventory, not a claim of full legacy parity. Last source review: 2026-11-14. The console uses authenticated `/littly/api/console/*`; `public/shim.js` rewrites URLs while preserving HTTP status, request bodies, cancellation, multipart uploads and native EventSource behavior. Unknown operations fail explicitly.

## Implemented surfaces

| Surface | Current implementation | Verification boundary |
| --- | --- | --- |
| Authentication and navigation | Real owner token login/session/logout; settings remain accessible before onboarding completes; worldbook/rules/growth/album/proactive/mail/MCP navigation restored | Actual browser login and page navigation passed |
| Chat | Timestamp/ID cursor pagination, soft delete/restore, owner send scope, edit/regenerate APIs, native SSE, call cards and image/audio pieces; call turn internals excluded from normal history | Browser send through a local model fixture, delete/reload and regenerate/reload passed; cursor/restore covered by Go tests |
| AI and voice settings | URL/key/chat model update the live client; independent growth model is used by evaluation; voice runtime credentials/model/reference/speed/temperature persist, ordinary responses expose secret-presence flags | Browser model save/reload/chat generation and voice save passed; secret handling covered by tests |
| Character | Active owner card fields round-trip; PNG `chara` text chunk import/export | Go PNG decode/export/import and field round-trip tests passed |
| Worldbook and rules | Persistent entry CRUD, shared literal/regex match evaluator and test endpoint, runtime probability/priority; persistent rules content and enabled state | Browser create/reload/match and rules save/reload passed |
| Growth | Real model evaluation into proposals; manual approval/reject/cancel/edited approval/rollback; two distinct evidence IDs per change, dimension movement at most one, total movement at most six; persisted daily review proposes without applying | Go evidence/approval/rollback/daily-window tests passed; page rendering checked |
| People and relations | Actual person updates; directed relation upsert/list; owner-visible memory profile; memory reads respect the core viewer boundary, mutations use the real backend | Relation/profile visibility and memory contracts covered by Go tests |
| Album | Bounded uploads, MIME validation, SHA-256 deduplication, authenticated retrieval, caption/tag/category editing/deletion, configurable multimodal analysis with persisted pending/done/failed results | Browser upload and narrow/dark rendering passed; local vision-provider fixture verified actual image bytes, model/key/config round-trip, persisted descriptions/tags and refresh |
| Appointments | Persistent create/cancel/list; due items claimed once; actual model/tool execution; failure recorded without fake delivery; media finalized onto the generated message | Browser create/reload and Go scheduling/failure tests passed |
| MCP | CRUD, Cursor import/export, secret-safe list views, actual stdio/HTTP SDK connection tests and paginated tools; `mcp_list_tools`/`mcp_call` are registered in the model tool path | HTTP fixture initialize/list/call tests passed; browser add/reload and genuine missing-command failure passed |
| Mail | Persisted credentials, secret-safe status, actual SMTP/IMAP authentication, IMAP list/search/read, SMTP send, explicit dry run and credential removal; model `mail_status/list/search/read/send` reuse the same backend | Configuration/preview/secret tests and local SMTP acceptance fixture exist; no live mailbox login or external delivery was performed |
| Model business tools | `schedule_message`, `cancel_schedule`, `list_schedules`, `view_album`, `send_photo`, mail tools and `speak` are registered. Photo lookup is metadata search. Web photo/audio output is queued and attached once to a persisted message; failed generations clear pending media | Business tests cover owner scope, strict arguments, shared schedules, photo references/media consumption, SMTP acceptance, IMAP literal handling and playable audio persistence using fixtures |
| Ordinary audio replies | `speak` calls Fish TTS using runtime configuration, validates MP3 bytes, persists an audio artifact and exposes authenticated playback; chat renders actual audio controls | Fixture test covers audio persistence/provider failure; live Fish synthesis and browser audio playback were not exercised |
| QQ and identity | Real OneBot status/probe/config/reconnect; hashed five-minute, single-use binding codes; channel handlers consume codes and resolve shared owner identity | Channel/binding workstream supplies runtime tests; no live QQ account was used by this console verification |
| Bilibili and X | Browser cookie login/probe/logout, explicit cached-check timestamps, persisted write control/dry run; shared social dispatcher implements supported read/write commands and aliases. Bili QR uses passport generate/poll and imports returned cookies; UI encodes the QR locally | Social dispatcher tests and QR generate/poll fixture passed; browser QR rendering used an explicit response fixture, not a platform login |

## Remaining compatibility work

The following are concrete outstanding contracts or limitations in the current source:

1. **Character registry:** only the active owner character is implemented. Additional character creation/deletion, presets and avatar upload remain unavailable. PNG import replaces the active owner card; it does not create an independent character registry entry.
2. **Worldbook placement:** `before`/`after` entries now inject on the respective sides of the character block; matching probability/priority and an 8k-rune total budget are enforced. Full parity of every legacy field remains to review.
3. **Chat buffer and editing UI:** pending web messages are persisted per conversation, merged for 15 seconds, limited to 10/4000 runes, expire after five minutes, atomically claimed once, and auto-flushed by the service loop. Failures are surfaced and not falsely marked sent. The chat row still has no inline edit affordance; SSE sends persisted message rows but not the complete legacy tool/status/buffer event journal.
4. **Memory console contracts:** staging, domain README/profile source-document editing and consolidation/dream status are not fully exposed. The current profile is generated from visible memory entries. Typed tombstones, invalidation, explanation/restoration, tags/importance/event-time editing and history/includeDeleted lists are implemented through the core atomic vault/store persistence boundary and pass regression tests. Actual MemoryPage verification passed: open a timeline entry, confirm invalidation, inspect the retained tombstone body/reason, restore it from the forgotten pool, reload and confirm it returns to the timeline.
5. **Album semantic analysis:** `/photos/analyze` still fails explicitly. There is no completed vision-analysis queue or semantic categorization contract. `view_album` searches captions/tags/categories; it must not be described as image understanding. Web photo references are implemented; external-channel photo delivery is unavailable.
6. **Mail normalization and mutations:** MIME/encoded-header decoding, attachment extraction/download, reply threading, read/unread flags and other mailbox mutations remain absent. IMAP read returns the received body, which may retain MIME encoding. SMTP acceptance is not proof of recipient delivery.
7. **Channel console gaps:** SnowLuma image/container lifecycle, install/remove/logs/QR management and official QQBot remain unavailable. The OneBot adapter is an externally managed connection; this is disclosed in status. `wechat` now aliases the iLink bridge switch, with auth-proxied enable/status and scanner lifecycle.
8. **Settings and onboarding:** web-search provider configuration, registration writes and full legacy onboarding creation semantics remain incomplete. Embedding availability is read from actual core configuration, but this console does not offer complete embedding-provider editing. The wizard still exposes creation steps that need contract reconciliation with the single-person instance.
9. **Other legacy administration routes:** `/plugins/*`, `/debug/*`, `/stats/activity`, global search and seed routes are not supplied by the console router. Some retained pages therefore render explicit unavailable/error states. `/system/overview` must not be treated as fully migrated because its route exists.
10. **Navigation and command coverage:** Bilibili/X pages remain directly routable but are not listed in the current side navigation. Supported social commands are defined by the shared dispatcher; arbitrary legacy CLI flags/options are intentionally rejected. Account status is a cached check, not continuous authentication monitoring. Extract-cookie currently probes the instance browser; it does not scan arbitrary host browser profiles.
11. **Scope of model business tools:** scheduling, `send_photo` and `speak` are web-owner only. Cross-channel appointment delivery and ordinary audio/photo delivery need dedicated adapters. Ordinary TTS is an explicit model tool; enabling voice does not automatically synthesize every text response.

Completed work must not remain on the pending list: MCP model execution, mail/schedule/photo/audio model tools, ordinary `speak`, Bili QR, relation persistence, PNG card import/export and daily growth proposals have implementations. Their narrower limits above remain explicit.

## Prioritized continuation backlog

| Priority | Next bounded implementation | Acceptance criterion |
| --- | --- | --- |
| P1 | Album vision analysis | `/photos/analyze` invokes a configured vision provider, persists caption/tags/status or a real failure, and album reload shows result |
| P1 | Remaining memory console documents and jobs | Staging, domain README/profile source docs and consolidation/dream status have real read/write endpoints |
| P2 | Character registry, avatar and presets | Create/select/import/export/delete distinct characters with correct ownership and persistent avatars |
| P2 | Mail MIME and mailbox mutations | Encoded and multipart fixtures decode correctly; reply/flags mutate selected UID and report outcomes |
| P2 | SnowLuma lifecycle and QQBot | Container start/stop/remove/logs and official account setup have real effects |
| P2 | Settings/onboarding/admin parity | Retained forms have supported contracts or explicit capability states; registration/search/seed never silently succeed |
| P3 | Richer stream events and external media delivery | Tool/status events reconnect; external image/audio delivery has platform receipts

## Runtime and build evidence

Verification environment: `http://127.0.0.1:18080/littly/`, isolated temporary instance data and a deterministic OpenAI-compatible fixture at `127.0.0.1:18081`. No production static distribution or live external account was overwritten. Temporary source dependency symlinks were removed after verification.

Last frontend build performed by this workstream: isolated Docker context `colima-littly-verify`, `node:24.22.1-bookworm-slim`, source copied to `.build/console`, then `vue-tsc --noEmit` and `vite build`. Both passed; Vite transformed 3105 modules and completed in 2.30 seconds. `docker/littly-console` was untouched. Build warnings were the pre-existing native-config-loader `__dirname` warning and the intentional non-module shim script warning.

Last console-only race regression before this documentation refresh: `go test -race ./internal/littly/app -run '^TestConsole'` passed in 2.588 seconds. Combined final handoff regression: `go test -race ./internal/littly/app -run '^(TestConsole|TestBusiness|TestSocialCommand)'` passed in 4.562 seconds, including the new memory edit/invalidate/history/restore/vault-file round-trip test. The preceding combined pass before the tombstone addition completed in 5.054 seconds.

Actual browser checks passed: login; eight restored feature pages; world entry creation/reload/match; rules save/reload; appointment creation/reload; photo upload; voice save; MCP creation/reload and genuine connection failure; model URL/key/model save/reload; generated chat; delete/reload; regenerate/reload; memory timeline invalidation/tombstone inspection/forgotten-pool restore/reload. JavaScript errors were empty in those checks. A narrow/dark album state was captured and inspected. QR rendering used an explicit response fixture and is not evidence of successful Bilibili authentication.

Screenshots outside the checkout:

| File under `/tmp/littly-ui-evidence/` | What it shows |
| --- | --- |
| `worldbook-saved.png`, `worldbook-match.png` | Persisted entry after reload and matching test |
| `rules-saved.png` | Rules text persisted after reload |
| `proactive-saved.png` | Created appointment visible after reload |
| `album-uploaded.png`, `album-narrow-dark.png` | Uploaded photo and 390px dark layout |
| `mcp-saved.png`, `mcp-real-failure.png` | Persisted server configuration and real failed connection |
| `model-roundtrip.png` | Model settings persisted; key remains concealed |
| `chat-reply.png`, `chat-deleted-reload.png`, `chat-regenerated.png` | Actual fixture reply, persistent deletion and regeneration |
| `memory-invalidated.png`, `memory-restored.png` | Actual MemoryPage tombstone body/reason and restored timeline after reload |
| `settings-final.png` | Latest settings UI, including Deepgram and corrected empty search field |
| `bili-qr-fixture.png` | Latest Bili UI and local QR rendering from an explicit fixture |

Older page-only images (`worldbook.png`, `rules.png`, `growth.png`, `album.png`, `proactive.png`, `mcp.png`, `email.png`, `settings.png`) show the earlier navigation/rendering pass; prefer the specific later interaction evidence above. Screenshots establish observed UI states, not live external-service delivery or human QA.
