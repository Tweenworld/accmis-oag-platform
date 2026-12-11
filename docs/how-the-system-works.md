# How ACCMIS Works — Technical Architecture & Engineering Record

This document describes the **actual implemented architecture** of `accmis-oag-platform` as verified in `services/`, `web-portal/`, `db/migrations/001–011`, and `infra/`, including how the system was built across slices, the engineering challenges solved, what remains for full production deployment, and how the remaining gaps are being closed. The stakeholder-facing companion is [how-the-system-works-plain-language.md](how-the-system-works-plain-language.md).

---

## 0. What the System Does (Functional Summary)

ACCMIS is the Commission's case-management platform. It has six functional surfaces:

1. **Public front door** — bilingual complaint intake (English/Kiswahili), crisis screening (`1199`), advocate fuzzy search, file tracking with reference + one-time secret, Certificate of Good Standing verification, and a K-anonymity public scorecard.
2. **Counter desk** — keyboard-first walk-in triage with an offline IndexedDB queue, idempotent replay, and thermal-ticket printing.
3. **Advocate reply desk** — roll-scoped served cases, count-by-count Section 53 replies, append-only versions, late-reply flagging, whistleblower redaction, and a Safe-Harbor instalment proposal.
4. **Staff workbench** — ethical-wall-aware case lists, watermarked `512×512` document tiles (no raw downloads), Section 53 service recording, maker-checker approvals, and envelope-encrypted IHADR mediation notes.
5. **Cryptographic strongroom** — CDR sanitization, SHA-256 + s.106B sealing, Ed25519 + ML-DSA-65 certificate signing, whistleblower redaction, DLP tiles, K-anonymity scrubbing, and OAIS/e-discovery packaging.
6. **Durable workflow and integration layer** — Temporal timers for statutory deadlines, NATS JetStream events, ACL adapters with circuit breakers/DLQs for nine external ecosystems, and an air-gapped Python AI worker.

The system is deliberately built so that each surface degrades cleanly. The public site, replies, mediation, certificates, and statistics do not depend on the AI worker; signed-certificate verification fails closed (`503`/`not_checked`) rather than showing a false "valid".

---

## 1. Deployment Topology & Network Isolation

```text
Browser (http://localhost:3000)
  │  Same-origin HTTP only; opaque __Host-accmis_sid / accmis_sid cookie (no JWTs in browser)
  ▼
web-portal (Next.js 16.4.6, React 19, Node 24.22.3)
  ├── src/proxy.ts                 Security headers, Cache-Control: no-store, X-Robots-Tag, optimistic workstation redirect
  ├── src/app/api/auth/*           OIDC PKCE (acc-staff), demo-login (acc-demo), Valkey session store & refresh lock
  └── src/app/api/v1/[...path]     BFF streaming forwarder (strips Auth/X-Actor-*, 1 MiB JSON cap, CSRF)
        │  http://kong:8000 (accmis_edge_net)
        ▼
Kong 3.9.0 (DB-less declarative infra/kong/kong.yml)
  │  Rate limits: /api/v1/public/complaints/track (20/min), /api/v1 (120/min)
  ▼
core-go-api (Go 1.26+, Huma v2.41, Chi v5, pgx/v5, sqlc)
  ├── SQL (accmis_app_user, NOSUPERUSER NOBYPASSRLS) ──▶ PostgreSQL 18.7 (pgvector, FORCE RLS, 001–011)
  ├── mTLS gRPC (:50051)                             ──▶ crypto-vault-rust (Rust 1.100, #![forbid(unsafe_code)])
  ├── HTTP Transit API                               ──▶ OpenBao 2.2.0 (ihadr-notes DEK wrap/unwrap)
  ├── Rate-limit / Cache / Idempotency               ──▶ Valkey 8.1.1 (password-authenticated)
  └── Durable Workflows & Async Bus                  ──▶ Temporal 1.23.1 & NATS JetStream 2.11.1

core-go-worker (Go 1.26+, Temporal Worker, Mailpit SMTP/API)
ai-voice-python (Python 3.12, isolated on accmis_ai_net — implemented in code, intentionally stopped in local demo)
```

### Three-Bridge Isolation (`docker-compose.yml`)
1. **`accmis_data_net` (`internal: true`)**: PostgreSQL `5432` (no published host port), Valkey `6379`, NATS `4222`, SeaweedFS `8333`/`9333`, OpenBao `8200`, Temporal `7233`, OPA `8181`, `crypto-vault-rust:50051`, `core-go-api`, `core-go-worker`, Keycloak DB leg, Mailpit SMTP leg.
2. **`accmis_ai_net` (`internal: true`)**: NATS and `ai-voice-python` only. `ai-voice-python` holds zero database drivers, zero DB credentials, and has no network route to PostgreSQL `5432`.
3. **`accmis_edge_net` (bridge, `172.18.0.0/16`)**: Kong (`8000`), `web-portal` (`3000`), Keycloak (`8080`), `core-go-api`, Mailpit UI (`8025`).

---

## 2. Implemented & Verified vs. Planned / Next

| Capability | Status | Implemented Reality & Verification Evidence |
| :--- | :--- | :--- |
| **PostgreSQL 18.7 Kernel (`001`–`011`)** | **Implemented & Verified** | `uuidv7()` PKs, bitemporal `WITHOUT OVERLAPS` rules, `FORCE ROW LEVEL SECURITY` on `ihadr_mediation_notes`, `complaints`, `complaint_allegations`, `help_forms`, `advocate_replies`, `safe_harbor_proposals`, `whistleblower_redaction_terms`. Append-only triggers on `audit_merkle_log`, `advocate_replies`, `ihadr_mediation_notes`. Verified by `tests/sql/slice1_hardening_test.sql`, `slice3b_advocate_reply_test.sql`, `slice3c_ihadr_notes_test.sql`. |
| **BFF Auth, Sessions & Proxy (`web-portal`)** | **Implemented & Verified** | Zero-dependency RESP2 client (`src/lib/server/valkey.ts`), opaque 256-bit `sid` cookie (`__Host-accmis_sid`/`accmis_sid`), `30m` idle / `8h` absolute TTL, per-session Valkey refresh lock (`SET NX PX`), CSRF (`Origin` in `APP_ORIGINS` + `X-Requested-With`), `1 MiB` JSON cap (`MAX_JSON_BODY_BYTES`), Server Component `requireRole(...)` on `/triage`, `/reply`, `/cases`. Verified by `15/15` `test:bff`, `check:headers` (`11/11`), `check:bundles`. |
| **Public Intake, Tracker, CoGS & Scorecard** | **Implemented & Verified** | Bilingual `/intake` + EN/SW/Sheng crisis guard (`1199`), Valkey 24h cap, `X-Idempotency-Key`, HMAC tracking secret (`/track`), 4-state CoGS verification (`verified`/`failed`/`unknown`/`not_checked`, `503` when vault down for signed certs, `COGS-DEMO-VALID-001` via `cmd/demoseed`), and K-anonymity ($k \ge 5$) `/kpis` scorecard excluding `is_demo` rows. |
| **Advocate Section 53 Reply (Slice 3b)** | **Implemented & Verified** | `GET /api/v1/advocate/cases`, `GET /api/v1/advocate/cases/{complaintId}`, `POST /api/v1/advocate/cases/{complaintId}/reply` (UUID-addressed; no `ACC/YYYY/NNNNN` in URL paths). Roll-scoped RLS (`app.p105_roll_number`), requires `s53_notice_served_at IS NOT NULL`, `RedactWhistleblower` via vault (`WITHHELD` fail-closed), append-only versions, `is_late` from server time, `shopspring/decimal` + `BigInt` Safe-Harbor schedule, `audit_merkle_log`. |
| **Workbench & IHADR Notes (Slice 3c)** | **Implemented (pending commit)** | `GET /api/v1/workbench/cases` (`COUNSEL`, `MEDIATOR`, `SUPERVISOR`, excluding `RESTRICTED_ETHICAL_WALL` unless caller's `sub` is in `ethical_wall_panel_subs`). `POST` (`MEDIATOR`) & `GET` (`MEDIATOR`, `AUDITOR`) `/api/v1/workbench/complaints/{complaintId}/ihadr-notes`: `note_id` generated first, 256-bit DEK, AES-256-GCM (96-bit nonce, length-prefixed AAD `(complaint_id, note_id, created_by_sub, key_version)`), wrapped by OpenBao Transit `ihadr-notes` (`OPENBAO_IHADR_TOKEN` non-root policy, or `IHADR_WRAP_KEY` outside prod). Uniform `403` and `"Restricted"` UI panel for non-mediators. |
| **Rust Cryptographic Vault (`crypto-vault-rust`)** | **Implemented & Verified** | `#![forbid(unsafe_code)]`, mTLS gRPC (`:50051`), CDR sanitization, `Ed25519` + `ML-DSA-65` + CBOR Base45 CoGS signing/verification, whistleblower redaction, `512×512` DLP watermarked PNG tiles, K-anonymity scrubbing, OAIS/e-discovery packaging, Typst PDF/UA templates (`38/38` `cargo test` pass). |
| **AI Worker & Async Bridge (Slice 3d)** | **Code Exists / Bridge Pending** | `services/ai-voice-python` (Faster-Whisper INT8, Piper TTS, Docling/PaddleOCR, BGE-M3) is implemented as an offline NATS worker, but **intentionally stopped** in local Compose (`ai_models_cache` not bootstrapped) to avoid multi-GB CUDA PyTorch builds. The Go HTTP upload/polling bridge (`/api/v1/ai/*`, `ai_jobs`, `ai_processed_completions`) is next phase (Slice 3d). |
| **Production KMS, WORM & Live Agencies** | **Local Dev Stand-Ins** | OpenBao runs `server -dev` (in-memory keys); SeaweedFS `3.85` does not enforce S3 Object Lock COMPLIANCE mode; Temporal uses `auto-setup:1.23.1`; external agencies use `acl/simulator.go` in demo mode; production OIDC PKCE + WebAuthn MFA (`acr = "mfa"`) in `realm-accmis.json` is not yet exercised end-to-end against hardware keys. |

---

## 3. Approach & Engineering Challenges Solved

### The approach
- **Vertical slices, not horizontal layers.** Each slice delivers one complete, demonstrable path (intake → tracker → verification; auth → counter; advocate reply; mediation) with its database migration, API, UI, and SQL/Go/browser tests before the next slice starts. This keeps a working system at every step.
- **The database is the last line of defence.** Role isolation is enforced in PostgreSQL (`FORCE ROW LEVEL SECURITY`, append-only triggers, grants) as well as in the API and the UI. A bug in one layer must not expose another role's data.
- **Fail closed, and say so.** When the vault, redaction, or signature check is unavailable, the system withholds or reports "not checked" rather than guessing "valid".
- **Separate demo from production by construction.** Reference data, synthetic demo rows, demo personas, demo certificate serials, and demo sign-in are guarded and filtered, not merely labelled.
- **No secrets in the browser.** The browser holds an opaque session cookie; tokens, database credentials, and signing keys stay server-side.
- **Prove it, do not assert it.** Every slice ends with `go vet`/`test`/`build`, SQL isolation proofs, `typecheck`/`lint`/`build`, header/bundle/BFF checks, and a live run.

1. **Zero-Trust BFF & Cache Boundary (`proxy.ts` + `check:headers`)**: Static route lists repeatedly missed newly added pages (such as `/track` serving `s-maxage=31536000`). Replaced with a catch-all matcher in `src/proxy.ts` that excludes only immutable `_next/static` assets, stamps `Cache-Control: no-store` and `X-Robots-Tag: noindex, nofollow, noarchive` on all dynamic responses, and is enforced in CI by filesystem-discovering every page in `scripts/check-headers.mjs`.
2. **Real Client IP vs. Spoofed Forwarding Headers**: Integration tests showed rate limiters keyed on raw `X-Forwarded-For` could be bypassed. Replaced with `TRUSTED_PROXY_CIDRS` (`172.18.0.0/16` for Kong) in `core-go` so forwarding headers are honored only when the direct transport peer is a configured trusted proxy.
3. **Demo / Reference Data Separation & Sequence Alignment (`008`, `009`, `010`, `011`)**: Moved synthetic rows out of migrations into `db/seeds/demo/001_kenya_demo_baseline.sql` (guarded by `DEMO_MODE=true` and `ENV!=production`), enforced `NO CYCLE` on `acc_ref_number_seq` with `GREATEST(setval(...))` so new intakes never collide with seeded references, and separated `COGS-DEMO-*` from `COGS-YYYY-NNNNN` via bidirectional `CHECK` constraints.
4. **Uniform `403` Refusal Before Body Validation (`workbench_ihadr.go`)**: Huma validates request bodies before running handlers, which caused a `CLERK` sending an invalid body to receive `422` instead of `403` (leaking endpoint structure). Added `requireRoleMiddleware` immediately after `auth.requireActor` so unauthorized roles always receive an identical `403` regardless of payload or note existence.
5. **Keycloak UUID Alignment (`realm-acc-demo.json` + `init-stack`)**: Pinned deterministic UUIDs for demo personas in `realm-acc-demo.json` matching `staff_officers.keycloak_sub`, and added idempotent reconciliation in `scripts/init-stack.{ps1,sh}` for existing dev Keycloak volumes so `GetActiveStaffOfficerBySub` never mismatches.
6. **Offline Container Builds (`Dockerfile`, `valkey.ts`)**: Removed external `# syntax=docker/dockerfile:1.7` BuildKit directives (which failed in offline TLS environments), used `CARGO_BUILD_JOBS=1..2` to avoid `moxcms` OOM in Rust release builds, and wrote a zero-dependency RESP2 client (`src/lib/server/valkey.ts`) so `web-portal` needs no external npm Redis packages.

---

## 4. Database Kernel (`001`–`011`), RLS & Cryptography

- **Transaction-scoped RLS (`services/core-go/internal/db/rls_tx.go`)**: `db.WithRLSContext` opens a `pgx.ReadCommitted` transaction as `accmis_app_user` (`NOSUPERUSER NOBYPASSRLS`) and binds `app.user_role`, `app.current_role`, `app.user_sub`, `app.actor_sub`, and `app.p105_roll_number` via `set_config(..., true)`.
- **Startup Guards (`services/core-go/internal/config/guards.go`)**: `ENV=production` refuses to start if any demo flag is truthy, if `KEYCLOAK_ISSUER_URL`/`KEYCLOAK_JWKS_URL` references a demo realm (`acc-demo`), if `COMPLAINANT_ID_PEPPER`/`TRACKING_CODE_KEY` are weak/default, or if OpenBao Transit is unconfigured (`IHADR_WRAP_KEY` is forbidden in production).
- **IHADR Envelope Encryption (`internal/domain/ihadr_crypto.go`)**: Length-prefixed AAD (`uint32` big-endian length + field bytes for `complaint_id`, `note_id`, `created_by_sub`, `key_version`) prevents delimiter-collision attacks. Decryption rebuilds AAD from row columns and never trusts `aad_sha256`. OpenBao Transit uses a narrow `accmis-ihadr-notes` policy (`transit/encrypt/ihadr-notes` and `transit/decrypt/ihadr-notes` only) via `OPENBAO_IHADR_TOKEN`.

---

## 5. Registered `core-go-api` Routes

| Method & Path | Auth / Role | Purpose |
| :--- | :--- | :--- |
| `GET /healthz`, `GET /readyz` | Public | Process liveness and Postgres + Rust vault mTLS readiness |
| `POST /api/v1/complaints/intake` | Public (`X-Idempotency-Key`) | Bilingual intake, crisis guard (`1199`), 24h Valkey cap, HMAC tracking secret |
| `GET /api/v1/public/advocates/search` | Public | Trigram search with `Wakili`/`Advocate` stripping |
| `POST /api/v1/public/complaints/track` | Public | Reference + tracking secret lookup (Kong 20/min limit) |
| `GET /api/v1/public/cogs/verify` | Public | 4-state CoGS verification (`serial` or `token`) via Rust vault |
| `GET /api/v1/executive/scorecard` | Public | K-anonymity ($k \ge 5$) scrubbed quarterly scorecard |
| `POST /api/v1/cogs/apply` | Authenticated | 4-factor Art. 47 CoGS clearance adjudication |
| `POST /api/v1/evidence/seal` | Authenticated | Streaming CDR sanitization + s.106B WORM seal via vault |
| `GET /api/v1/advocate/cases`, `GET .../cases/{complaintId}`, `POST .../reply` | `ADVOCATE` (or `ADMIN`) | Roll-scoped served cases, whistleblower redaction, append-only reply + Safe-Harbor |
| `GET /api/v1/workbench/cases` | `COUNSEL`, `MEDIATOR`, `SUPERVISOR` | Non-staged cases excluding `RESTRICTED_ETHICAL_WALL` unless on panel |
| `GET / POST /api/v1/workbench/complaints/{complaintId}/ihadr-notes` | `MEDIATOR`/`AUDITOR` (GET), `MEDIATOR` (POST) | Envelope-encrypted IHADR notes (`Cache-Control: no-store`, uniform `403` otherwise) |
| `POST /api/v1/workbench/complaints/{complaintId}/record-service`, `.../correct-service` | `COUNSEL`, `SUPERVISOR` | Records/corrects s.53 service and 14-day deadline |
| `GET /api/v1/workbench/complaints/{complaintId}/tiles` | Workbench roles | Watermarked `512×512` PNG DLP canvas tile |
| `POST /api/v1/workbench/supervisor/batch-approve` | `SUPERVISOR`, `COMMISSIONER` | Maker-checker recommendation decision |
| `POST /api/v1/admin/ediscovery/export` | Dual-custody admin | Bates-stamped e-discovery package |
| `POST /api/v1/integrations/ussd/callback` | Gateway | USSD callback & post-closure CSAT |

---

## 6. What Is Missing for Full Implementation & How It Is Being Closed

| Gap | Why It Matters | Current State | Path to Close |
| :--- | :--- | :--- | :--- |
| **AI HTTP/NATS bridge (Slice 3d)** | Voice intake, receipt OCR, and semantic clustering are implemented in the Python worker but unreachable from the website. | Worker code exists and is intentionally stopped; no `/api/v1/ai/*` bridge or `ai_jobs` table. | Add job tables, an authenticated upload/polling API, NATS request/reply correlation, and the website recorder/OCR components; keep the worker air-gapped on `accmis_ai_net` with zero DB credentials. |
| **Live external agencies** | eCitizen, Judiciary e-Filing, OAG LCMS, PKI, LSK/Tribunal, OAG Dashboard, Gov SSO, Gov SMS/Email, and EDRMS must work in production. | Fail-tolerant adapters, circuit breakers, DLQs, and a local simulator exist; live credentials/endpoints do not. | Provision agency mTLS credentials and endpoints, exercise each of the three ACL modes (REST/webhook, SFTP batch, liaison portal), and load-test retry/DLQ behaviour. |
| **Production KMS, timestamping, and WORM** | Dev OpenBao is in-memory and SeaweedFS does not enforce S3 Object Lock COMPLIANCE; keys would be lost on rebuild and retention is not legally enforceable. | Dev stand-ins only. | Deploy persistent auto-unseal OpenBao/HSM, configure an RFC 3161 TSA (`VAULT_TSA_URL`), and use Object-Lock S3/WORM storage for 25-year retention. |
| **Hardware-key MFA step-up** | Ethical-wall and dual-custody actions must require a real second factor. | Realm supports WebAuthn/OTP; demo uses password direct grant (`acr`), untested with hardware keys. | Run a full WebAuthn enrollment/assertion ceremony, enforce `acr = "mfa"` on restricted routes, and verify break-glass dual custody end to end. |
| **Live basic-phone and diaspora channels** | Feature-phone complainants and Kenyans abroad need status and filing without a smartphone. | USSD callback, SMS milestone logic, and diaspora OIDC exist in code; carrier/IdP credentials missing. | Connect a carrier USSD/SMS gateway, register the `*xxx#` short code, and test diaspora passport + email OTP with the production IdP. |
| **Production HA/DR and retention policy** | `RPO=0`, `RTO<15m`, out-of-band backups, and legal-hold retention must be proven, not asserted. | Patroni/backup scaffolding and Temporal timers exist; production rehearsal not done. | Stand up the Patroni cluster, rehearse failover and air-gapped restore, and sign off the retention/legal-hold schedule. |

### Problems still being solved
1. **Statutory interpretation is not a coding decision.** Section 53 day-counting/service rules, tracker deadline display, reference-number reset, and whether a Safe-Harbor total may differ from the alleged principal are surfaced in the UI/API but left for counsel to confirm. The system records a flag (`total_differs_from_alleged_principal`) instead of silently deciding.
2. **Evidence retention versus convenience.** Raw restricted PDFs are deliberately unavailable to staff; every new "download" request must be designed as a watermarked tile or a dual-custody export, which constrains future features.
3. **Demo/production separation.** Demonstration rows, personas, serials, and sign-in must never leak into production totals or authentication. This is enforced by guards, `is_demo` filters, and startup checks, and is re-verified each slice.
4. **Offline-first correctness.** The counter queue must replay idempotently after a network cut; this is tested with browser network simulation and `X-Idempotency-Key`.
5. **Build reproducibility in low-connectivity environments.** External BuildKit directives, multi-GB CUDA wheels, and Rust release-build memory pressure were removed or isolated rather than assumed away.

---

## 7. Open Human Decisions Before Production

These are decisions for the Commission, not engineering choices to be made silently in code.

**Legal and statutory interpretation**
1. **Section 53 day-counting and service rules** — calendar days vs. working days, when service is deemed complete, and how corrected service affects the deadline.
2. **Tracker deadline display** — whether complainants see the exact statutory due date or a plain stage description.
3. **Safe-Harbor total vs. alleged principal** — the API currently reports `total_differs_from_alleged_principal` when a proposed plan differs from the sum of claimed KES amounts; counsel must decide whether that is permitted and, if so, on what basis.
4. **Reference-number reset** — whether `ACC/YYYY/NNNNN` restarts each year and how historic references remain resolvable.
5. **Retention schedule** — how long mediation notes, audio, transcripts, tracking secrets, and closed files are kept, and how legal holds interact with the 25-year archive.
6. **Lost tracking code** — the re-issue/identity-verification process when a complainant loses the receipt secret.

**Identity, access, and sessions**
7. **Real advocate account provisioning** — who creates respondent-advocate accounts and how a `p105_roll_number` claim is proven; self-registration must not be allowed.
8. **Persona-to-`staff_officers` linkage** — the production rule that binds a Keycloak subject to a staff record.
9. **Session lifetimes** — confirm or change the current `30m` idle / `8h` absolute session policy.
10. **Production step-up MFA** — whether `POST /ihadr-notes` and `RESTRICTED_ETHICAL_WALL` actions must require hardware WebAuthn `acr = "mfa"` rather than the demo's password grant.
11. **Production realm TLS** — set `sslRequired` explicitly in the production realm.
12. **Public scorecard exposure** — `/kpis` and `/api/v1/executive/scorecard` are public in code; confirm that matches the intended publication policy in `AGENTS.md`.
13. **Trusted proxy configuration** — decide the production `TRUSTED_PROXY_CIDRS` and whether `TRUSTED_IP_HEADER` is used at all.

**Data quality and language**
14. **Unsigned register rows** — a seeded or migrated register row can currently appear valid; decide whether unsigned historical entries must be visibly marked.
15. **Kiswahili review** — formally review the Kiswahili UI and notice wording with a qualified translator.
16. **Demonstration conduct** — the demo passphrase policy, whether demo data may ever be loaded on a public host, and how a public tunnel exposes `demo-login`.
17. **Body and upload limits** — JSON bodies are capped at `1 MiB`; decide the limits for audio, evidence, and e-discovery uploads.

**Operational readiness**
18. **Production KMS/timestamp/WORM** — persistent auto-unseal OpenBao/HSM, RFC 3161 TSA, and S3 Object Lock COMPLIANCE storage.
19. **IHADR reader & assignment rules** — confirm whether `AUDITOR` retains read access and whether a dedicated `assigned_mediator_id` column is needed on `complaints`.
20. **Live agency credentials** — eCitizen, Judiciary, LSK/Tribunal, Gov SSO, SMS/email, and EDRMS onboarding.
21. **HA/DR rehearsal** — Patroni failover plus air-gapped restore sign-off (`RPO=0`, `RTO<15m`).

For the stakeholder-oriented narrative, see [docs/how-the-system-works-plain-language.md](how-the-system-works-plain-language.md).
