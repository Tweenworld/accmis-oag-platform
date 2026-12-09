# AGENTS.md — Sovereign Operational Constitution & Technical Specification
## Project: ACCMIS (`accmis-oag-platform` — Advocates Complaints Commission Management Information System)
### Target Delivery: 11 December 2026 | Sovereign Licensing: 100% Free OSI Open Source (KES 0 Forever)
### Client & Statutory Mandate:
- **Client**: Republic of Kenya — Office of the Attorney General (OAG) & Advocates Complaints Commission (ACC)
- **Governing Statutes**: Advocates Act (Cap 16), SOPPEC Code, Kenya Evidence Act (Cap 80, s.106B), Kenya Data Protection Act (KDPA 2019), Public Finance Management Act (PFM Act 2012), Public Archives and Documentation Service Act (Cap 19), Witness Protection Act (Cap 79), Law Reform Act (Cap 26), Law of Succession Act (Cap 160), Limitation of Actions Act (Cap 22), Computer Misuse & Cybercrimes Act (2018), Constitution of Kenya (Arts. 47, 48, 50, 54).

---

## 1. MISSION & ARCHITECTURAL INVARIANTS (CI FITNESS GATES)

Every autonomous AI coding agent and software engineer working on `accmis-oag-platform` must strictly enforce the following **6 Non-Negotiable System Invariants**. Any commit, PR, or generated code that breaches any invariant will fail the automated CI Architecture Fitness Test harness (`tests/fitness_invariants_test.go` + Playwright CI) and be rejected immediately.

1. **Zero External DB-to-DB Coupling**:
   - PostgreSQL port `5432` lives strictly on the internal `accmis_data_net` network.
   - All 9 external ecosystems (`eCitizen`, `Judiciary e-Filing`, `OAG LCMS`, `Digital Signature PKI`, `Disciplinary Tribunal / LSK`, `OAG Dashboard`, `Government SSO`, `Gov SMS/Email Gateway`, `EDRMS`) connect exclusively via OpenAPI 3.1 HTTP/JSON endpoints protected by Kong mTLS, OPA ABAC policies, and Valkey `X-Idempotency-Key` headers.
   - External network access to port `5432` is permanently firewalled.

2. **Zero-PII & K-Anonymity ($k \ge 5$) on Outbound Analytics**:
   - Outbound analytics payloads for `OAG LCMS` (court statistics only) and `OAG Dashboard` (aggregate KPIs) MUST pass through Rust `privacy_scrubber.rs` (`SovereignVaultService.ScrubAggregateMetrics`).
   - All personal names, National IDs, phone numbers, P.105 Roll numbers, and `ACC/` internal reference IDs are stripped.
   - Any county or violation category cell where `count < 5` MUST be suppressed or binned into composite buckets to defeat small-cell re-identification attacks.

3. **Kernel IHADR "Without Prejudice" Row-Level Security Firewall**:
   - In-House Alternative Dispute Resolution (IHADR) mediation proceedings are legally confidential.
   - Any query executing against `ihadr_mediation_notes` MUST run inside a transaction executing `SET LOCAL app.user_role = $role` via `db.WithRLSContext(...)` as the non-superuser `accmis_app_user` (`NOBYPASSRLS`).
   - PostgreSQL `FORCE ROW LEVEL SECURITY` physically returns `0` rows to `PROSECUTOR`, `COUNSEL`, and `CLERK` roles. Only `MEDIATOR` and `AUDITOR` roles may read raw notes (and only `MEDIATOR` may write). Only the binary outcome (`SETTLED` vs. `IMPASSE`) crosses over to the prosecution file.

4. **Non-Custodial Financial Clearing (PFM Act 2012)**:
   - ACCMIS never holds, escrows, or routes complainant restitution through government bank accounts. Restitution is transferred directly party-to-party (Respondent Advocate to Complainant).
   - ACCMIS acts solely as a verifiable audit clearinghouse: verifying bilateral M-Pesa receipts, bank RTGS slips, and `COURT_OFFSET` entries across ISO 4217 currencies (`KES`, `USD`, `GBP`, `EUR`) with CBK exchange rates.
   - State statutory fees (CoGS application fees) are collected via eCitizen and reconciled directly to National Treasury IFMIS revenue ledgers, strictly separated from client restitution.

5. **Sovereign On-Premise AI Execution (KDPA 2019 s.48)**:
   - Voice Speech-to-Text (STT), Text-to-Speech (TTS), OCR document processing, and vector embeddings run 100% on-premise within OAG sovereign infrastructure (`HF_HUB_OFFLINE=1`, `TRANSFORMERS_OFFLINE=1`).
   - The Python AI worker (`ai-voice-python`) has **zero database credentials** and communicates exclusively via NATS JetStream / gRPC.
   - Quantized INT8 execution fallbacks ensure full CPU/GPU compatibility. Zero audio frames, biometric tokens, or PII bytes ever leave Kenya.

6. **UI-to-Kernel Security & Accessibility Parity (WCAG 2.2 AAA + Zero-Leak DLP)**:
   - Every frontend action maps 1:1 to a strongly typed OpenAPI 3.1 or gRPC contract generated from `contracts/openapi/accmis-v1.yaml`.
   - Sensitive evidentiary documents render strictly inside HTML5 `<canvas>` tiles (`512x512` PNG) generated on-the-fly by Rust `dlp_watermark.rs` (`RenderWatermarkedTile`) with `Cache-Control: no-store` and dynamic Staff-ID/IP/EAT-Timestamp canary watermarks; raw PDF downloads are strictly forbidden for restricted files.
   - Motion primitives honor `prefers-reduced-motion` (instant `0ms` execution), and walk-in counter operations support 100% keyboard-only navigation (`Tab` -> `Enter` -> `Ctrl+P`).

---

## 2. PINNED POLYGLOT TECH STACK & SYSTEM RATIONALE (KES 0 FOREVER)

| Layer | Pinned Open-Source Stack | License | Agent Engineering Rationale & Mandatory Rules |
| :--- | :--- | :--- | :--- |
| **Control Plane (85%)** | Go 1.26.11+ (or 1.27.4 with `crypto/mldsa`), Huma v2, Chi v5, `pgx/v5`, `sqlc`, `go-imap/v2`, Temporal Go SDK, `sony/gobreaker/v2`, `shopspring/decimal` | BSD-3 / MIT | 20-year civil service maintainability; static compilation; native Temporal SDK; auto OpenAPI 3.1 via Huma v2. **Strict Linters**: `nilaway` (zero nil panics), `exhaustruct` (no uninitialized struct fields). Zero raw SQL strings outside `db/queries/*.sql`. |
| **Crypto & Vault (15%)** | Rust 1.100.0 (`edition = "2024"`), `tonic 0.13`, `prost 0.13`, `sha2`, `ed25519-dalek`, `pqcrypto-dilithium` (or `oqs`), `lopdf`, `image`, `qrcode`, `ciborium`, `base45`, `rust_decimal`, `aws-sdk-s3` | Apache 2.0 / MIT | Zero-memory CVE security (`#![forbid(unsafe_code)]`), `.cargo/config.toml` (`global-min-publish-age = "3 days"`), `core::mem::DropGuard` for raw evidence buffers, deterministic 1.x builds. High-throughput CDR sanitization, streaming SHA-256 digests, RFC 3161 timestamps, hybrid X.509 PAdES + NIST ML-DSA signing, CBOR Base45 QR generation, K-Anonymity scrubbing, DLP canvas tiles, and OAIS SIPs. |
| **Workflows, Bus & Cache** | Temporal `v1.32.2` (`temporalio/auto-setup:1.32.2`), NATS JetStream `2.11.1`, Valkey `8.1.1`, `gobreaker` | MIT / Apache 2.0 / BSD-3 | Temporal v1.32.2 provides Task Queue Fairness & Standalone Activities for multi-year statutory timers. NATS JetStream handles async messaging and SSE UI push. Valkey 8.1.1 provides caching and `X-Idempotency-Key` locks without SSPL restrictions. |
| **DB, WORM, KMS & IAM** | PostgreSQL `18.7` (`pgvector/pgvector:pg18`), SeaweedFS `3.85`, OpenBao `2.2.0`, Keycloak `26.8.2`, OPA `1.4.2`, Kong `3.9.0`, Patroni | PostgreSQL / Apache 2.0 / MPL 2.0 | PG 18.7 provides native `uuidv7()`, `WITHOUT OVERLAPS` temporal PKs, `RETURNING old.*, new.*`, `pgvector`, and `pg_trgm`. SeaweedFS WORM (COMPLIANCE mode) stores tamper-proof legal records. OpenBao manages Transit Ed25519, ML-DSA, & PII KEKs. Keycloak 26.8.2 handles Gov SSO, eCitizen OIDC, Diaspora OTP, & FIDO2 WebAuthn. OPA evaluates ABAC ethical walls. |
| **Local AI & Document Gen** | Python 3.12, Faster-Whisper (`large-v3-turbo` INT8), SeamlessM4T, Piper TTS, Docling, PaddleOCR, `BAAI/BGE-M3` (1024-dim), Typst | MIT / Apache 2.0 | Isolated Python 3.12 microservice (`HF_HUB_OFFLINE=1`, zero DB credentials). Handles EN/SW/Sheng transcription, M-Pesa/PDF tamper forensics, and semantic embeddings. Typst compiles tagged PDF/UA legal orders in `<30ms` without Chromium bloat. |
| **Frontend & Design System** | Node.js `24.22.3-alpine` (LTS), Next.js `16.4.6` (Active LTS, Turbopack), React 19, TypeScript 5.8+, Tailwind CSS v4, Framer Motion, `shadcn/beUI`, Lucide/Iconly, `openapi-typescript` + `openapi-fetch`, `idb`, `pdf-lib` | MIT | Typed client auto-generated from `contracts/openapi/accmis-v1.yaml`. Turbopack default bundler. Next.js 16 `src/proxy.ts` network boundary, async `params`/`cookies()`/`headers()`, `Cache-Control: no-store` on workbench/CoGS routes. "Sovereign Editorial FinTech" UI, Offline IndexedDB queue, WebUSB ESC/POS thermal printing, WebRTC KSL relay. |

---

## 3. MONOREPO REPOSITORY STRUCTURE (`accmis-oag-platform/`)

```text
accmis-oag-platform/
├── AGENTS.md                                          # Sovereign engineering charter & 45-req agent contract
├── Makefile                                           # Master build, migrate, codegen, lint & CI fitness commands
├── docker-compose.yml                                 # Isolated sovereign multi-network container stack
├── .env.example                                       # Canonical environment variable dictionary
├── .gitignore                                         # Blocks .env, AI model weights, coverage & .sip.tar artifacts
│
├── contracts/                                         # LOCKED DAY-1 INTERFACE CONTRACTS (Source of Truth)
│   ├── openapi/
│   │   └── accmis-v1.yaml                             # OpenAPI 3.1 spec covering internal API + all 9 external agencies
│   └── proto/
│       └── vault.proto                                # gRPC contract (Go <-> Rust s.106B, CoGS PQC, K-Anon, DLP, OAIS)
│
├── db/                                                # POSTGRESQL 18.7 KERNEL SCHEMA, VIEWS & SEED DATA (Data Person 1)
│   ├── migrations/
│   │   ├── 001_init_schema.sql                        # uuidv7(), WITHOUT OVERLAPS, FORCE RLS, roles & Merkle triggers
│   │   └── 002_quarterly_views.sql                    # All 14 Slide 7 KPIs, 13 SOPPEC counts & Zero-PII LCMS views
│   ├── queries/
│   │   ├── complaints.sql                             # sqlc typed queries (intake, triage, RLS transactions, clustering)
│   │   ├── cogs_sanctions.sql                         # sqlc typed queries (CoGS clearance, s.62 stays, s.71 restorations)
│   │   └── ledger_audit.sql                           # sqlc typed queries (cent-exact recovery ledger & Merkle log)
│   └── seed/
│       └── 003_kenya_baseline.sql                     # 47 counties, 8 OAG regions, Q1 FY26/27 KPIs, DTC 134/19 & 22/20
│
├── services/
│   ├── core-go/                                       # GO 1.26.11+ CONTROL PLANE & WORKFLOWS (Software Dev 1)
│   │   ├── Dockerfile                                 # Multi-stage build targets: `api` and `worker`
│   │   ├── go.mod                                     # Module `accmis-oag-platform/core-go`
│   │   ├── sqlc.yaml                                  # sqlc v2 codegen configuration
│   │   ├── cmd/
│   │   │   ├── api/main.go                            # Huma v2 OpenAPI 3.1 HTTP server + /healthz + /readyz
│   │   │   └── worker/main.go                         # Temporal worker, go-imap email poller & NATS ACL consumers
│   │   └── internal/
│   │       ├── db/
│   │       │   ├── rls_tx.go                          # Mandatory `WithRLSContext` (`SET LOCAL app.user_role`) (R06)
│   │       │   └── sqlcgen/                           # [AUTO-GENERATED] sqlc Go data access layer
│   │       ├── vaultpb/                               # [AUTO-GENERATED] protoc Go gRPC client stubs
│   │       ├── domain/
│   │       │   ├── intake_dedup.go                    # 4-channel intake, pgvector dedup, Valkey rate limit & vexatious flag
│   │       │   ├── crisis_guard.go                    # Zero-latency EN/SW/Sheng self-harm (1199) & violence guard (R13)
│   │       │   ├── triage_jurisdiction.go             # 13 SOPPEC risk tiers, >6yr limitation & HC taxation hold (R02, R24)
│   │       │   ├── allocation_wellness.go             # CoI graph exclusion, non-conflict attestation & trauma cap (R31)
│   │       │   ├── cogs_clearance.go                  # Art. 47 4-factor CoGS clearance matrix & s.62 stay checks (R09, R21)
│   │       │   ├── ihadr_ledger.go                    # Non-custodial FX ledger, COURT_OFFSET & safe-harbor plans (R17, R19)
│   │       │   ├── succession_orphan.go               # Cap 160 estate substitution & orphaned client receivership (R25, R26)
│   │       │   ├── tribunal_commission.go             # Quorum order book, Affidavit of Charge & Gazette builder (R32)
│   │       │   ├── ussd_csat.go                       # *xxx# USSD callback handler & post-closure SMS CSAT pulse (R31, R37)
│   │       │   ├── legacy_migration.go                # 3-wave legacy file import & QR sticker pairing (R16)
│   │       │   └── admin_nocode.go                    # Bitemporal rules editor, Forma Pauperis & E-Discovery gate (R33, R45)
│   │       ├── workflows/
│   │       │   ├── preliminary_inquiry.go             # Temporal 14-day s.53 timer, NO_ACC_RESPONSE & Maker-Checker (R02, R39)
│   │       │   ├── ihadr_settlement.go                # Temporal Safe-Harbor installment watchdog & default escalation (R19)
│   │       │   ├── cogs_workflow.go                   # Temporal priority CoGS fan-out & human edge-case signal (R09)
│   │       │   └── archival_lifecycle.go              # Temporal post-closure legal-hold check & OAIS SIP trigger (R35)
│   │       └── acl/
│   │           ├── adapters.go                        # 3-Mode Agency ACL (REST/Webhooks, SFTP batch, Liaison Portal) (R04)
│   │           ├── circuit_breaker.go                 # Sony gobreaker v2 + NATS JetStream DLQ retry wrapper (R04)
│   │           └── simulator.go                       # Built-in External Agency Simulator (LSK/DT & Judiciary webhooks)
│   │
│   ├── crypto-vault-rust/                             # RUST 1.100.0 CRYPTO, DLP & ARCHIVAL VAULT (Software Dev 2)
│   │   ├── Dockerfile                                 # Distroless hardened Rust 1.100.0 + Typst binary container
│   │   ├── Cargo.toml                                 # tonic, sha2, lopdf, image, qrcode, ciborium, aws-sdk-s3
│   │   ├── build.rs                                   # tonic-build protobuf compiler hook
│   │   ├── .cargo/
│   │   │   └── config.toml                            # Enforces `global-min-publish-age = "3 days"` supply-chain rule
│   │   ├── templates/                                 # Typst PDF/UA (ISO 14289) official OAG/ACC instrument templates
│   │   │   ├── sec106b_certificate.typ                # Evidence Act Cap 80 s.106B(4) Certificate
│   │   │   ├── cogs_certificate.typ                   # Certificate of Good Standing + CBOR QR seal
│   │   │   ├── cogs_refusal.typ                       # Constitution Art. 47 written CoGS denial notice
│   │   │   ├── s53_notice.typ                         # Statutory 14-day Preliminary Inquiry Notice
│   │   │   ├── affidavit_of_charge.typ                # Advocates Disciplinary Tribunal s.60 Pleading
│   │   │   └── kenya_gazette.typ                      # Official Kenya Gazette Suspension / Strike-Off notice
│   │   └── src/
│   │       ├── main.rs                                # #![forbid(unsafe_code)] mTLS tonic gRPC server (:50051)
│   │       ├── cdr_sanitizer.rs                       # PDF/image Content Disarm & Reconstruction + DropGuard (R07)
│   │       ├── sec106b_sealer.rs                      # SHA-256 + RFC 3161 TSA + ML-DSA + SeaweedFS WORM lock (R07)
│   │       ├── cogs_signer.rs                         # X.509 PAdES + Post-Quantum ML-DSA + CBOR QR signer (R08)
│   │       ├── privacy_scrubber.rs                    # Zero-PII & K-Anonymity (k>=5) + Cap 79 INF-YYYY-XXX redactor (R05, R28)
│   │       ├── dlp_watermark.rs                       # 512x512 PNG canvas tile renderer + Staff-ID/IP canary watermark (R29)
│   │       └── oais_packager.rs                       # Bates-stamped E-Discovery & ISO 14721 2050 OAIS SIP builder (R34, R35)
│   │
│   └── ai-voice-python/                               # AIR-GAPPED PYTHON 3.12 SOVEREIGN AI WORKER (Data Person 2)
│       ├── Dockerfile                                 # Offline Python 3.12 container (HF_HUB_OFFLINE=1, zero DB drivers)
│       ├── pyproject.toml                             # faster-whisper, piper-tts, docling, paddleocr, sentence-transformers
│       ├── worker_main.py                             # NATS JetStream consumer + /healthz + /readyz endpoint
│       ├── stt_tts_pipeline.py                        # Faster-Whisper INT8 (EN/SW/Sheng) + Piper TTS read-back (R11)
│       ├── ocr_forensics.py                           # Docling + PaddleOCR M-Pesa extractor & PDF tamper detector (R18)
│       ├── semantic_embedder.py                       # BAAI/BGE-M3 1024-dim vector generator for pgvector clustering (R27)
│       └── active_learning.py                         # Anonymized quarterly gold-standard tuning dataset logger (R44)
│
├── web-portal/                                        # NEXT.JS 16.4.6 + SHADCN/BEUI FRONTEND (Software Dev 2)
│   ├── Dockerfile                                     # Node 24.22.3 LTS standalone Next.js 16 production build
│   ├── package.json                                   # Next.js 16.4.6, React 19, Tailwind v4, Framer Motion, idb, pdf-lib
│   ├── next.config.ts                                 # Strict images.localPatterns & security headers
│   └── src/
│       ├── proxy.ts                                   # Next.js 16 network boundary (Cache-Control: no-store, CSP, auth)
│       ├── styles/
│       │   └── tokens.css                             # Sovereign Editorial FinTech tokens (#0B192C, #006600, #B5121B, #D97706)
│       ├── types/
│       │   └── generated/
│       │       └── accmis-api.d.ts                    # [AUTO-GENERATED] OpenAPI 3.1 TypeScript types
│       ├── lib/
│       │   ├── api-client.ts                          # Typed openapi-fetch wrapper with X-Idempotency-Key & Keycloak JWT
│       │   └── offline-queue.ts                       # IndexedDB PWA offline counter triage queue & sync engine (R15)
│       ├── components/
│       │   ├── DynamicIslandSync.tsx                  # Online Sovereign Sync vs. Amber Offline Queue status pill (R15)
│       │   ├── VoiceIntakeRecorder.tsx                # EN/SW/Sheng WebRTC mic + Piper TTS Confirm/Thibitisha modal (R11)
│       │   ├── KSLSignLanguagePiP.tsx                 # Art. 54 Kenyan Sign Language PiP guide & WebRTC interpreter (R12)
│       │   ├── MobileDocStitcher.tsx                  # Client-side camera deskew, compression & PDF stitching (R36)
│       │   ├── TiledDLPViewer.tsx                     # Zero-download watermarked PNG canvas + OCR bounding boxes (R29, R42)
│       │   └── AgencySimulatorDrawer.tsx              # Live hackathon simulator for LSK/DT & Judiciary webhooks
│       └── app/
│           ├── layout.tsx                             # Root WCAG 2.2 AAA layout + MotionConfig reducedMotion="user"
│           ├── (public)/
│           │   ├── intake/page.tsx                    # Bilingual Citizen Wizard + KSL PiP + s.106B receipt lock (R11-R14)
│           │   └── verify/page.tsx                    # Public CoGS QR Verifier + EAC Cross-Border Bar lookup (R08, R10)
│           ├── (counter)/
│           │   └── triage/page.tsx                    # 20-sec keyboard-first walk-in triage + offline PWA + QR print (R15)
│           ├── (advocate)/
│           │   └── reply/page.tsx                     # Structured count-by-count reply + Safe-Harbor plan builder (R19, R41)
│           ├── (workbench)/
│           │   └── cases/page.tsx                     # Split-screen State Counsel workbench + Amber RLS IHADR room (R06, R42)
│           └── (executive)/
│               └── kpis/page.tsx                      # Zero-PII 14-KPI Scorecard, 47-County Heatmap & Admin Studio (R01, R45)
│
├── infra/                                             # INFRASTRUCTURE, IAM, ABAC & AIR-GAPPED DR (Software Dev 1 & Data 1)
│   ├── kong/
│   │   └── kong.yml                                   # Declarative Kong 3.9 routes, mTLS & rate-limit config (R03)
│   ├── keycloak/
│   │   └── realm-accmis.json                          # Pre-seeded staff, citizen & diaspora OIDC/FIDO2 realms (R29, R37)
│   ├── opa/
│   │   └── ethical_wall.rego                          # Need-to-know VIP ethical wall, FIDO2 ACR & Break-Glass rules (R29, R30)
│   ├── openbao/
│   │   └── init-kms.sh                                # Bootstraps Transit Ed25519, Post-Quantum ML-DSA & PII KEKs
│   ├── patroni/
│   │   └── patroni-ha.yml                             # Synchronous HA cluster config (RPO=0, RTO<15m) (R45)
│   └── backup/
│       └── airgap_pull.sh                             # Out-of-band pull-only ransomware backup script (R45)
│
├── scripts/                                           # OFFLINE MODEL BOOTSTRAP & SYNTHETIC TEST GENERATORS (Data Person 2)
│   ├── bootstrap_models.sh                            # Pre-caches Faster-Whisper INT8, Piper TTS & BGE-M3 locally
│   └── generate_synthetic_receipts.py                 # Generates test M-Pesa slips & bilingual complaints for QA
│
└── tests/                                             # MANDATORY CI ARCHITECTURE FITNESS GATES (Data Person 1)
    ├── go.mod                                         # Test suite dependencies
    ├── fitness_invariants_test.go                     # All 14 architectural, RLS, K-Anon, PQC & WCAG CI fitness gates
    └── temporal_timetravel_test.go                    # Fast-forward tests for 14d s.53 timers & Safe-Harbor defaults
```

---

## 4. "SOVEREIGN EDITORIAL FINTECH" UI/UX DESIGN SYSTEM & ROUTE CONTRACT

### 4.1 Design Tokens & Accessibility Hierarchy
- **Semantic Color Palette** (`web-portal/src/styles/tokens.css`, $\ge 7:1$ WCAG 2.2 AAA contrast):
  - `Primary Sovereign Navy (#0B192C)`: Navigation bars, statutory headers, authoritative seals.
  - `Constitutional Forest Green (#006600)`: Verified CoGS seals, s.106B digest match, confirmed KES restitution.
  - `Crimson Statutory Alert (#B5121B)`: Overdue 14-day s.53 timers, enforced DT suspensions, crisis alerts.
  - `IHADR Seal Gold (#D97706)`: "Without Prejudice" mediation banner, confidential safe-harbor seals.
  - `Warm Canvas Surface (#F8FAFC)`: Low-glare editorial background for State Counsel reading 200-page files.
  - `Hairline Border (#E2E8F0)`: Crisp 1px structural separation.
- **Typography Pairing**:
  - `UI & Tables`: **Plus Jakarta Sans** / **Inter** with `font-variant-numeric: tabular-nums` (vertically aligns `KES 24,794,270.00`).
  - `Legal Instruments`: **Newsreader** / **Merriweather Serif** (affidavits, CoGS previews, Gazette notices).
  - `Digests & Refs`: **JetBrains Mono** (SHA-256 digests, P.105 roll numbers, `ACC/2026/NNNNN` references).
- **Motion & Keyboard Parity**:
  - `shadcn/beUI` Framer Motion primitives (`DynamicIsland`, `StatusIcon`, `AnimatedToastStack`, `Tabs`, `BeforeAfter`, `OTPInput`) + `PaperAnimation.ai` fold physics.
  - Duration capped at `150ms–250ms`; `prefers-reduced-motion` drops immediately to `0ms`.

### 4.2 End-to-End Cross-Domain Route Traceability Table

| Route | Auth / `src/proxy.ts` Gate | Primary UI Components | Huma v2 REST / gRPC Endpoints | DB Tables & Linked Capabilities |
| :--- | :--- | :--- | :--- | :--- |
| `/(public)/intake` | Public / eCitizen OIDC / Diaspora OTP | `VoiceIntakeRecorder`, `KSLSignLanguagePiP`, `MobileDocStitcher`, Crisis `1199` Banner | `POST /api/v1/complaints/intake`, `POST /api/v1/evidence/seal`, `GET /api/v1/public/advocates/search` | `help_forms`, `evidence_objects` (`Vault.SealEvidence`); R11, R12, R13, R36, R37, R44 |
| `/(public)/verify` | Public (unauthenticated) | `CoGSUnfoldCard`, `StatusIcon`, CBOR/ML-DSA Inspector, `*xxx#` USSD Simulator | `GET /api/v1/public/verify-cogs/{token}`, `GET /api/v1/public/eac-bar-status/{p105}`, `POST /api/v1/integrations/ussd/callback` | `cogs_requests`, `advocates`, `advocate_sanctions`; R08, R09, R10, R21, R37 |
| `/(counter)/triage` | Keycloak `CLERK` (`acc-staff`) | Keyboard-first 20s form (`Tab->Enter->Ctrl+P`), `DynamicIslandSync`, `KSLSignLanguagePiP` | `POST /api/v1/complaints/intake` (`X-Idempotency-Key`), `POST /api/v1/legacy/pull-digitize`, IndexedDB sync | `help_forms`, `evidence_objects` (Zero-Custody); R12, R14, R15, R16, R43 |
| `/(advocate)/reply` | Keycloak `ADVOCATE` (eCitizen/LSK) | `CountByCountReplyBuilder`, Exhibit Labeler, Safe-Harbor Plan, CoGS Checklist | `POST /api/v1/advocate/complaints/{id}/reply`, `POST /api/v1/cogs/apply`, `POST /api/v1/advocate/safe-harbor` | `complaint_allegations`, `cogs_requests`, Temporal `CoGSClearance` & `IHADRSettlement`; R09, R19, R33, R41 |
| `/(workbench)/cases` | Keycloak `COUNSEL` / `PROSECUTOR` / `MEDIATOR` / `SUPERVISOR` + FIDO2 (VIP) | `Cmd+K` Palette, `TiledDLPViewer`, `SentDeliveryTracker`, `IHADRWithoutPrejudiceHeader`, `AgencySimulatorDrawer` | `GET /api/v1/workbench/complaints/{id}/tiles/...`, `POST .../coi-attest`, `GET/POST .../ihadr-notes`, `POST .../ledger`, `POST /api/v1/workbench/supervisor/batch-approve` | `complaints`, `ihadr_mediation_notes` (`FORCE RLS`), `recovery_ledger_entries`, `notification_service_logs`; R06, R17, R18, R20, R22–R32, R38–R42 |
| `/(executive)/kpis` | Keycloak `COMMISSIONER` / `AUDITOR` / `ADMIN` | 14-KPI Scorecard, `CountyKAnonHeatmap` (`k<5` shields), CSAT Pulse, No-Code Admin Studio, E-Discovery | `GET /api/v1/executive/scorecard`, `PUT /api/v1/admin/rules`, `POST /api/v1/admin/ediscovery/export`, `POST /api/v1/demo/advance-clock` (demo only) | `mv_quarterly_acc_scorecard`, `statutory_rules_bitemporal`, `document_templates`, `audit_merkle_log`; R01, R02, R05, R34, R35, R44, R45 |

---

## 5. COMPLETE 45-CAPABILITY IMPLEMENTATION MATRIX (R01 – R45)

| ID | Capability Name | Stack & Artifact | Full Unabridged Technical Specification |
| :--- | :--- | :--- | :--- |
| **R01** | All 14 Empirical KPIs | `ART-DB-007` (Postgres + Go) | Expose all 14 quarterly KPIs: 3,433 running files baseline; 1,243 walk-in logs separate from 416 Q1 registered complaints (650 FY25/26, 654 FY24/25); CoGS (105 received, 97 approved, 8 denied); IHADR (79 referred, 21 settled, 58 escalated); KES 24,794,270.00 exact restitution; DT filings (47) and dispositions (49: 37 Settled, 6 Convicted, 5 Withdrawn, 1 Abated, 0 Acquitted); 3 suspensions, 1 strike-off (DTC 134/19, 172/23, 316/23, 22/20); 2 outreach events (1,330 law students). |
| **R02** | All 13 SOPPEC Codes | `ART-DB-007` (Postgres + Go) | 1-to-many `complaint_allegations` supporting all 13 codes without double-counting: `WITHHOLDING_FUNDS` (48.0%), `FAILURE_TO_ACCOUNT` (17.5%), `FAILURE_RENDER_SERVICES` (17.4%), `FAILURE_INFORM_CLIENTS`, `LACK_OF_INTEGRITY`, `OVERCHARGING`, `WITHOUT_INSTRUCTIONS`, `WITHHOLDING_DOCUMENTS`, `BREACH_UNDERTAKING`, `NO_PRACTISING_CERT`, `DISHONOURED_CHEQUE`, `NO_ACC_RESPONSE` (auto-appended on 14-day timeout), and `CONFLICT_OF_INTEREST`. |
| **R03** | All 9 External Contracts | `ART-GW-001` (Kong + Huma) | OpenAPI 3.1 contracts with mTLS, rate limiting, and Valkey `X-Idempotency-Key` across: (1) eCitizen, (2) Judiciary e-Filing, (3) OAG LCMS, (4) PKI, (5) Disciplinary Tribunal/LSK, (6) OAG Dashboard, (7) Gov SSO, (8) Gov SMS/Email, (9) EDRMS. External port 5432 blocked. |
| **R04** | 3-Mode Asymmetric ACL | `ART-ACL-009` (Go + NATS) | Anti-Corruption Layer supporting: Mode 1 (real-time REST/webhooks), Mode 2 (scheduled SFTP signed CSV/XML batch drops), Mode 3 (MFA Liaison Portal manual fallback), wrapped in `gobreaker/v2` circuit breakers, retries, and DLQs. |
| **R05** | Zero-PII & K-Anonymity | `ART-PRIV-006` (Rust Vault) | Outbound analytics pass through Rust `privacy_scrubber.rs`: strips PII/names/IDs/phones/refs, and suppresses or bins cells where `count < 5` to prevent small-cell re-identification attacks. |
| **R06** | IHADR "Without Prejudice" RLS | `ART-DB-007` (Postgres RLS) | Kernel `FORCE ROW LEVEL SECURITY` on `ihadr_mediation_notes` evaluates `SET LOCAL app.user_role = $role`. Physically returns 0 rows to `COUNSEL`/`PROSECUTOR`. Only binary outcome (`SETTLED` vs. `IMPASSE`) crosses over. |
| **R07** | s.106B Evidence & CDR | `ART-SEC-005` (Rust + SeaweedFS) | Rust CDR sanitization (strips JS/macros/ZIP bombs/polyglots), streaming SHA-256, RFC 3161 timestamp, SeaweedFS WORM (COMPLIANCE mode), and Typst Section 106B Certificate. |
| **R08** | Hybrid Post-Quantum CoGS | `ART-SEC-005` (Rust + OpenBao) | Signs CoGS using hybrid envelope: classical X.509 PAdES + NIST Post-Quantum ML-DSA backed by OpenBao PKI. Embeds signed CBOR Base45 QR code with OCSP revocation and daily Merkle Gazette anchoring. |
| **R09** | Fair CoGS Clearance Matrix | `ART-WF-004` (Go + Temporal) | 4 parallel checks: (1) Active LSK Roll & Practising Cert, (2) Zero enforced DT suspensions/strike-offs, (3) Zero overdue unanswered s.53 notices, (4) Zero active prima facie Tribunal charges. Unverified complaints do not auto-deny (Art. 47). |
| **R10** | EAC Cross-Border Bar API | `ART-GW-001` (Go OpenAPI) | Public endpoint `GET /api/v1/public/eac-bar-status/{p105}` enables East African Law Societies (Uganda, Tanzania, Rwanda, Burundi, South Sudan) and embassies to verify advocate standing in real-time without exposing complaint details. |
| **R11** | Sovereign Voice AI | `ART-VOICE-011` (Python INT8) | On-premise Faster-Whisper INT8 + SeamlessM4T (Kenyan English, Kiswahili, Sheng) + Piper TTS read-back (`HF_HUB_OFFLINE=1`). Raw `.opus` audio sealed under s.106B. Extracts names, amounts, and SOPPEC codes for citizen confirmation (`Confirm / Thibitisha`). |
| **R12** | PWD & Kenyan Sign Language | `ART-VOICE-011` (Next.js + Typst) | WCAG 2.2 AAA screen-reader ARIA semantics, high contrast, tagged accessible PDF/UA documents (Art. 54). Embedded KSL videos on wizard steps and WebRTC KSL interpreter queue at walk-in counters and virtual mediation rooms. |
| **R13** | Crisis & Violence Guard | `ART-SAFE-013` (Go Intake) | Zero-latency multilingual intent screening at intake. Detects suicidal despair or imminent physical violence; triggers immediate Kenya Red Cross `1199` / Befrienders helpline modal and dispatches urgent priority alert to Senior Duty Officer. |
| **R14** | Zero-Custody Physical Evidence | `ART-CORE-003` (Go + Counter) | Original title deeds, cheques, and banking slips are scanned in front of citizens and returned immediately with a signed Physical Evidence Receipt containing SHA-256 checksums. Retained physical exhibits sealed in serialized tamper-evident barcode bags. |
| **R15** | 20-Sec Counter & Offline PWA | `ART-CORE-003` (Next.js PWA) | Keyboard-driven 20-second triage form for walk-in clerks (`Tab` -> `Enter` -> `Ctrl+P`) with ESC/POS thermal ticket printing. IndexedDB offline buffer stores records during Nairobi fiber cuts, auto-syncing via `X-Idempotency-Key` on reconnect. |
| **R16** | 3-Wave Legacy Migration | `ART-CORE-003` (Go + Docling) | Digitizes 3,433 legacy files: Wave 1 bulk imports metadata registers into `LEGACY_STAGED` and prints physical QR stickers; Wave 2 performs pull-to-digitize OCR when files are pulled for hearings; Wave 3 batch scans closed archives into WORM/EDRMS. |
| **R17** | PFM Act Non-Custodial Ledger | `ART-CORE-003` (Go + Postgres) | Complainant restitution is paid directly party-to-party. ACCMIS verifies bank RTGS and M-Pesa receipts across ISO 4217 currencies (`KES`, `USD`, `GBP`, `EUR`) with CBK rates, tracked in `AGREED_PRINCIPAL`, `STATUTORY_INTEREST`, `TAXED_COSTS_OFFSET`, `INSTALLMENT_VERIFIED`, and `COURT_OFFSET`. |
| **R18** | M-Pesa / PDF Slip Forensics | `ART-AI-010` (Python + Postgres) | Global `UNIQUE` constraint on `external_tx_ref` blocks M-Pesa/bank slip recycling across cases. Python PDF metadata forensics inspects incremental-save anomalies and image-editing signatures (Photoshop/Canva). |
| **R19** | Early Safe-Harbor Plan | `ART-WF-004` (Temporal Go) | Automated resolution pathway during Days 1–14 of Section 53 notice: if an advocate admits liability and commits to a verified installment plan, Temporal tracks milestones and auto-escalates defaults to prosecution. |
| **R20** | Bitemporal Rules Engine | `ART-WF-004` (Postgres + Go) | Stores statutory SLAs, fines, and SOPPEC codes in `statutory_rules_bitemporal` with PG 18 `PRIMARY KEY (rule_code, valid_period WITHOUT OVERLAPS)`. Evaluates cases strictly under the law in force on `incident_date` (Art. 50(2)(n)). |
| **R21** | High Court s.62 Stays & s.71 | `ART-CORE-003` (Postgres + Go) | Models `hc_stay_order_ref` (High Court s.62 stay pending appeal) and `reinstatement_order_ref` (Chief Justice s.71 reinstatement) on `advocate_sanctions`. Dynamic active-enforcement check pauses or lifts CoGS/LSK blocks while retaining full audit history. |
| **R22** | Case Re-Opening & Consolidation | `ART-CORE-003` (Postgres + Go) | Closed or abated files (`CLOSED_NO_PRIMA_FACIE`, `DT_ABATED`) can be formally re-opened upon discovery of new material evidence, tracking `reopened_from_complaint_id` for parent-child audit continuity. |
| **R23** | Parallel Police / Civil Litigation | `ART-CORE-003` (Go + Judiciary) | Captures Police OB numbers, criminal case numbers, and civil suit numbers at intake. Coordinates sub judice stays via Judiciary e-Filing ACL and records `COURT_OFFSET` entries to prevent double recovery. |
| **R24** | Limitation & HC Taxation Gate | `ART-CORE-003` (Go Triage) | Flags claims older than 6 years (Cap 22) unless `fraud_concealment_pleaded` is true. For `OVERCHARGING`, runs Remuneration Order scale estimator and places file on `AWAITING_HC_TAXATION` pending High Court taxing officer ruling. |
| **R25** | Estate Succession (Cap 160) | `ART-CORE-003` (Go + Postgres) | Supports survival of financial claims upon complainant death (Cap 26 / Cap 160) by verifying Grants of Letters of Administration and substituting `estate_representative_pii_enc` into payout ledgers. |
| **R26** | Orphaned Client Receivership | `ART-CORE-003` (Go + Postgres) | When an advocate is `STRUCK_OFF` or `DECEASED` (`DT_ABATED`), automatically clusters all open complaints under `ORPHANED_RECEIVERSHIP` to generate a consolidated claim schedule for the LSK Compensation Fund. |
| **R27** | Mass-Victim Syndicate Dockets | `ART-CORE-003` (Go + pgvector) | Automatically detects surges ($\ge 5$ complaints within 30 days against one advocate/firm with BGE-M3 cosine similarity $> 0.82$) and groups them under a `SYNDICATE_MASS_VICTIM` Master Docket with separate victim recovery sub-ledgers. |
| **R28** | Whistleblower Cap 79 & Sua Sponte | `ART-PRIV-006` (Rust + Go) | Supports Commission-initiated investigations under s.53(4) (`SUA_SPONTE`). Rust `privacy_scrubber.rs` masks informant identities behind sealed `INF-YYYY-XXX` tokens under Witness Protection Act (Cap 79). |
| **R29** | VIP Ethical Walls & Tiled DLP | `ART-IAM-002` (OPA + Rust) | Complaints against judges, Senior Counsel, or state nominees are marked `RESTRICTED_ETHICAL_WALL`, requiring FIDO2 WebAuthn and OPA need-to-know rules. Documents render as `512x512` watermarked PNG canvas tiles; raw PDF downloads are disabled. |
| **R30** | Break-Glass Dual-Custody & Merkle | `ART-DB-007` (Postgres + Rust) | Append-only SHA-256 hash-chained `audit_merkle_log` (`REVOKE UPDATE, DELETE` + trigger). Out-of-scope access to ethical wall files requires 2-person Break-Glass approval (`break_glass_approver_sub`) and triggers immediate SIEM alerts. |
| **R31** | CoI Graph, Trauma Cap & CSAT | `ART-CORE-003` (Go Allocation) | Auto-screens `officer_conflict_registry` against respondents before assignment; mandates `coi_attestation_signed_at` on first file open; enforces `max_trauma_cap` rotation; sends 1-question SMS CSAT pulse (1–5) after closure. |
| **R32** | Commission Order Book & Gazette | `ART-DOC-012` (Go + Typst) | Generates Commissioner cause lists, records quorum-verified digital resolutions ($\ge 3$ `quorum_commissioner_subs`), and auto-formats statutory Kenya Gazette disciplinary notices via Typst. |
| **R33** | Forma Pauperis & IFMIS | `ART-CORE-003` (Go Finance) | Supports Art. 48 indigent fee waivers (`is_pauperis_waiver_approved`) issuing zero-balance eCitizen vouchers. Reconciles statutory CoGS fee revenue against National Treasury IFMIS ledgers separately from restitution. |
| **R34** | E-Discovery Subpoena SIP | `ART-EDISC-014` (Rust Vault) | Dual-custody export engine generating Bates-stamped, cryptographically signed PDF/A-1b production packages (with s.106B certificates, audit trails, and recovery ledgers) for EACC, Auditor-General, or Parliamentary PAC subpoenas. |
| **R35** | ISO 14721 OAIS 2050 SIP | `ART-STOR-008` (Rust + EDRMS) | Packages closed files into self-contained ISO 14721 OAIS archival SIPs (PDF/A-1b documents, UTF-8 JSON-LD metadata, s.106B manifest, plain-text schema documentation) transferred to EDRMS for 25+ year readability. |
| **R36** | Bilingual Fuzzy Search & Deskew | `ART-CORE-003` (Go + Next.js) | `pg_trgm` trigram fuzzy search across advocate names, firms, towns, and buildings (never requiring P.105 roll numbers at public intake). Mobile camera photo compression, deskewing, and PDF/A stitching in browser. |
| **R37** | USSD Status & Diaspora OIDC | `ART-GW-001` (Go + Keycloak) | `*xxx#` USSD webhook endpoint and automated SMS milestone alerts for feature-phone citizens. Keycloak Diaspora Passport + Email OTP authentication for complainants residing abroad. |
| **R38** | Email IMAP Ingestion | `ART-CORE-003` (Go Worker) | `go-imap/v2` background worker polling `acc@ag.go.ke`. Extracts sender headers, parses MIME attachments into staged Help Forms, and seals raw `.eml` files into SeaweedFS WORM under s.106B. |
| **R39** | Maker-Checker & Batch UI | `ART-WF-004` (Temporal + Next.js) | Blocks unilateral file closure or Tribunal referral behind mandatory Senior/Principal State Counsel MFA approval signals, paired with a prioritized Batch Approval UI in `/(workbench)/cases`. |
| **R40** | Multi-Channel Service Log | `ART-ACL-009` (Go + NATS) | Serves Section 53 statutory notices simultaneously via LSK email, eCitizen Advocate Portal, and Gov SMS. Logs delivery timestamps and read receipts in `notification_service_logs` to defeat Judicial Review service challenges. |
| **R41** | Structured Advocate Reply | `ART-CORE-003` (Next.js + Go) | Requires respondent advocates to answer count-by-count against each numbered allegation (`respondent_reply_text`, `respondent_plea_posture`) with mandatory exhibit tagging. |
| **R42** | Split-Screen Workbench | `ART-DOC-012` (Next.js UI) | Dual-pane workspace: Left pane hosts zero-download `TiledDLPViewer` with OCR search and s.106B badges; Right pane hosts structured Legal Opinion drafting and 1-click Affidavit of Charge generation. |
| **R43** | Multi-Office & Huduma Routing | `ART-CORE-003` (Go + Postgres) | Routes complaints by `office_region_id` across Nairobi HQ, 7 regional OAG hubs (`MOMBASA_REG`, `KISUMU_REG`, `NAKURU_REG`, `ELDORET_REG`, `NYERI_REG`, `MERU_REG`, `GARISSA_REG`), and offline-capable Huduma Centre kiosks. |
| **R44** | Vexatious Guard & AI Tuning Loop | `ART-AI-010` (Go + Python) | Throttles filings (max 3 Help Forms per 24h per `complainant_id_hash`) and flags bad-faith filers (`is_vexatious_flagged`). Logs State Counsel overrides of AI-suggested SOPPEC codes into a gold-standard dataset for quarterly local tuning. |
| **R45** | No-Code Admin, HA & DR | `ART-DB-007` (Go + Patroni) | Audited No-Code Admin Studio in `/(executive)/kpis` for updating statutory SLAs, SOPPEC definitions, RBAC rules, and Typst templates without code redeploys. Patroni HA ($RPO=0, RTO<15m$) and out-of-band pull-only air-gapped backups. |

---

## 6. POSTGRESQL 18.7 KERNEL SCHEMA & SECURITY CONTRACT

The canonical DDL lives in `db/migrations/001_init_schema.sql`, `db/migrations/002_quarterly_views.sql`, and `db/reference/003_kenya_baseline.sql`. All agents must adhere to these PostgreSQL 18.7 standards:

- **Primary Keys**: Use PostgreSQL 18 native `DEFAULT uuidv7()` (never `uuid_generate_v4()`).
- **Bitemporal Rules**: `statutory_rules_bitemporal` uses PG 18 SQL-standard `PRIMARY KEY (rule_code, valid_period WITHOUT OVERLAPS)` (never `btree_gist` `EXCLUDE USING gist`).
- **Role Separation**: `core-go` MUST connect as non-superuser `accmis_app_user` (`NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS`). Never connect application code as `postgres`.
- **IHADR Firewall (`R06`)**: `ihadr_mediation_notes` enforces `ENABLE ROW LEVEL SECURITY` AND `FORCE ROW LEVEL SECURITY` with policy `USING (current_setting('app.user_role', true) IN ('MEDIATOR', 'AUDITOR'))` and `WITH CHECK (current_setting('app.user_role', true) = 'MEDIATOR')`.
- **Immutable Audit Log (`R30`)**: `audit_merkle_log` enforces `REVOKE UPDATE, DELETE ON audit_merkle_log FROM accmis_app_user;` plus `trg_immutable_audit_merkle_log` (`BEFORE UPDATE OR DELETE`).
- **Search & Vector Indexes**: `idx_advocates_fuzzy_trgm` (`GIN ... gin_trgm_ops`) for R36 fuzzy search; `idx_help_forms_embedding_hnsw` (`HNSW vector_cosine_ops`) for R27 1024-dim BGE-M3 clustering.
- **Note on `CURRENT_DATE` in Generated Columns**: PostgreSQL forbids non-immutable functions (`CURRENT_DATE`) inside `GENERATED ALWAYS AS (...) STORED`. Evaluate date-window enforcement (`effective_from <= CURRENT_DATE AND (effective_until IS NULL OR effective_until >= CURRENT_DATE)`) in a SQL `VIEW` or query predicate rather than a `STORED` generated column.

---

## 7. gRPC CRYPTO/PRIVACY VAULT CONTRACT (`contracts/proto/vault.proto`)

`services/crypto-vault-rust` exposes `accmis.vault.v1.SovereignVaultService` over mTLS gRPC (`:50051`) with `#![forbid(unsafe_code)]`:

1. `rpc SealEvidence(stream SealEvidenceRequest) returns (SealEvidenceResponse);` — Client-streaming (`SealEvidenceMetadata` first, then `bytes chunk`); CDR sanitization, SeaweedFS WORM lock, SHA-256, RFC 3161 TSA, ML-DSA signature, s.106B(4) Typst PDF/UA.
2. `rpc VerifyEvidenceIntegrity(VerifyEvidenceIntegrityRequest) returns (VerifyEvidenceIntegrityResponse);` — Verifies WORM object SHA-256 & ML-DSA seal.
3. `rpc SignCoGSCertificate(SignCoGSCertificateRequest) returns (SignCoGSCertificateResponse);` — Typst CoGS PDF/UA + OpenBao X.509 PAdES + ML-DSA + signed CBOR Base45 QR token.
4. `rpc VerifyCoGSQRToken(VerifyCoGSQRTokenRequest) returns (VerifyCoGSQRTokenResponse);` — Verifies scanned QR CBOR Base45 classical + PQC signatures.
5. `rpc ScrubAggregateMetrics(ScrubAggregateMetricsRequest) returns (ScrubAggregateMetricsResponse);` — Zero-PII + K-Anonymity ($k \ge 5$) cell suppression for OAG LCMS & Dashboard.
6. `rpc RedactWhistleblower(RedactWhistleblowerRequest) returns (RedactWhistleblowerResponse);` — Cap 79 `INF-YYYY-XXX` masking.
7. `rpc RenderWatermarkedTile(RenderWatermarkedTileRequest) returns (RenderWatermarkedTileResponse);` — `512x512` PNG canvas tile with `DropGuard` memory zeroing + visible Staff-ID/IP/EAT canary + LSB steganographic marker.
8. `rpc ComputeAuditMerkleHash(ComputeAuditMerkleHashRequest) returns (ComputeAuditMerkleHashResponse);` — Deterministic SHA-256 Merkle chain digest for `audit_merkle_log`.
9. `rpc ExportSubpoenaBundle(ExportSubpoenaBundleRequest) returns (ExportSubpoenaBundleResponse);` — Dual-custody (`break_glass_approver_sub`) Bates-stamped PDF/A-1b subpoena bundle.
10. `rpc PackageOAISArchive(PackageOAISArchiveRequest) returns (PackageOAISArchiveResponse);` — ISO 14721 OAIS 2050 self-contained archival SIP.

---

## 8. 14 AUTOMATED CI/CD ARCHITECTURE & SECURITY FITNESS GATES

The test harness in `tests/fitness_invariants_test.go` and Playwright CI enforce all 14 mandatory fitness gates:

1. **`TestZeroDirectDBCoupling`**: AST & network socket assertion verifying zero external adapters, frontend modules, or Python workers contain DB driver imports or reach TCP port `5432`.
2. **`TestIHADRProsecutorRLSFirewall`**: Sets `SET LOCAL app.user_role = 'COUNSEL'` or `'PROSECUTOR'` and asserts `SELECT count(*) FROM ihadr_mediation_notes` returns `0`.
3. **`TestOAGDashboardZeroPIIAndKAnonymity`**: Asserts all cells with `count < 5` are suppressed and zero National IDs, phones, names, or `ACC/` refs exist in outbound LCMS/Dashboard payloads.
4. **`TestSection106BTamperDetection`**: Flips a single byte in SeaweedFS WORM storage and asserts verification fails with `ERR_EVIDENCE_DIGEST_MISMATCH`.
5. **`TestBitemporalNonRetroactivity`**: Asserts `incident_date = 2025-11-15` evaluates under pre-2026 rules even after a stricter rule is registered with `effective_from = 2026-06-01`.
6. **`TestTemporal14DayEscalationTimeSkip`**: Fast-forwards 14 days + 1 minute in Temporal test harness and asserts `NO_ACC_RESPONSE` is appended and supervisor escalation triggers.
7. **`TestCrisisInterceptorZeroLatency`**: Submits EN/SW/Sheng self-harm or violence phrases to `/intake` and asserts immediate `SELF_HARM_ALERT` and Kenya Red Cross `1199` helpline response.
8. **`TestDuplicateSlipAndStayOrderLogic`**: Asserts reusing an M-Pesa `external_tx_ref` fails with `ERR_DUPLICATE_PAYMENT_PROOF`, and logging an `hc_stay_order_ref` disables active sanction enforcement.
9. **`TestSyndicateAndReceivershipClustering`**: Seeds 5 complaints against one firm within 30 days and asserts `SYNDICATE_MASS_VICTIM` Master Docket creation; marks an advocate `STRUCK_OFF` and asserts `ORPHANED_RECEIVERSHIP`.
10. **`TestVIPEthicalWallAndCanaryWatermark`**: Asserts standard staff searches return 0 rows for `RESTRICTED_ETHICAL_WALL` files and rendered PNG tiles embed caller Staff-ID/IP/EAT canary watermarks.
11. **`TestEstateSubstitutionAndReopening`**: Asserts Grant of Letters of Administration substitutes the administrator into payout rights, and re-opening preserves `reopened_from_complaint_id`.
12. **`TestVexatiousThrottleAndCoIExclusion`**: Asserts a 4th Help Form within 24h from the same `complainant_id_hash` triggers `is_vexatious_flagged`, and CoI registry blocks conflicted counsel assignment.
13. **`TestWCAG22AAAAndReducedMotionParity`**: Playwright `axe-core` scan asserting zero WCAG 2.2 AAA violations, keyboard-only counter triage (`Tab` -> `Enter` -> `Ctrl+P`), and `0ms` fallback under `prefers-reduced-motion`.
14. **`TestOfflineCounterQueueIdempotentReplay`**: Playwright network-cut simulation verifying walk-in records persist in IndexedDB and sync idempotently on reconnect.

---

## 9. CANONICAL ENGINEERING CONTRACTS & AGENT RULES

### 9.1 Environment Variable Dictionary (`.env.example`)

| Variable | Service(s) | Default Local Value |
| :--- | :--- | :--- |
| `POSTGRES_SUPERUSER_PASSWORD` | `postgres`, `temporal`, `keycloak` | `dev_sovereign_pg18_secret` |
| `APP_DB_PASSWORD` | `core-go-api`, `core-go-worker`, `001_init_schema.sql` | `dev_app_rls_secret` |
| `DATABASE_URL` | `core-go-api`, `core-go-worker` | `postgres://accmis_app_user:dev_app_rls_secret@postgres:5432/accmis_sovereign?sslmode=disable` |
| `VALKEY_ADDR` / `VALKEY_PASSWORD` | `valkey`, `core-go-*` | `valkey:6379` / `dev_valkey_secret` |
| `NATS_URL` | `nats`, `core-go-*`, `ai-voice-python` | `nats://nats:4222` |
| `RUST_VAULT_GRPC_ADDR` | `core-go-*` | `crypto-vault-rust:50051` |
| `SEAWEED_S3_ENDPOINT` / `SEAWEED_WORM_BUCKET` | `crypto-vault-rust` | `http://seaweedfs:8333` / `accmis-sec106b-worm` |
| `OPENBAO_ADDR` / `OPENBAO_ROOT_TOKEN` | `openbao`, `crypto-vault-rust` | `http://openbao:8200` / `dev_openbao_sovereign_token` |
| `OPA_URL` | `core-go-api` | `http://opa:8181/v1/data/accmis/authz` |
| `TEMPORAL_HOST_PORT` | `core-go-*` | `temporal:7233` |
| `KEYCLOAK_ADMIN_PASSWORD` / `KEYCLOAK_ISSUER_URL` | `keycloak`, `core-go-api`, `web-portal` | `dev_kc_admin_secret` / `http://keycloak:8080/realms/acc-staff` |
| `HF_HUB_OFFLINE` / `TRANSFORMERS_OFFLINE` | `ai-voice-python` | `1` / `1` |
| `K_ANONYMITY_MIN_CELL_SIZE` | `crypto-vault-rust` | `5` |
| `ENV` | `core-go-api` | `demo` (enables `/api/v1/demo/advance-clock`) |

### 9.2 NATS JetStream Subject & Event Taxonomy
- Stream `ACCMIS_EVENTS` (`accmis.>`):
  - `accmis.intake.voice_submitted` (`core-go` -> `ai-voice-python`)
  - `accmis.intake.ocr_requested` (`core-go` -> `ai-voice-python`)
  - `accmis.intake.ai_completed` (`ai-voice-python` -> `core-go`)
  - `accmis.notice.s53_approved` (`core-go` -> ACL / `notification_service_logs`)
  - `accmis.acl.dlq.<agency>` (Dead-Letter Queue for failed external webhooks/SFTP)
  - `accmis.ai.override_recorded` (`core-go` -> `ai-voice-python/active_learning.py`)
  - `accmis.sse.case_updated` (`core-go` -> UI Server-Sent Events)

### 9.3 Canonical RFC 9457 Error Codes (`application/problem+json`)
All Huma v2 error responses MUST emit RFC 9457 Problem Details using these exact `code` values:
- `ERR_DAILY_INTAKE_LIMIT_EXCEEDED` (429 — >3 Help Forms in 24h, R44)
- `ERR_COI_ATTESTATION_REQUIRED` (403 — missing `coi_attestation_signed_at`, R31)
- `ERR_MAKER_CHECKER_VIOLATION` (403 — unilateral close/refer without `SUPERVISOR`, R39)
- `ERR_DUAL_CUSTODY_REQUIRED` (403 — missing `break_glass_approver_sub`, R30/R34)
- `ERR_STEP_UP_MFA_REQUIRED` (403 — FIDO2 WebAuthn ACR required for VIP ethical wall, R29)
- `ERR_EVIDENCE_DIGEST_MISMATCH` (409 — s.106B SHA-256 / ML-DSA verification failed, R07)
- `ERR_DUPLICATE_PAYMENT_PROOF` (409 — `external_tx_ref` already exists, R18)
- `ERR_INVALID_STATE_TRANSITION` (422 — illegal `complaints.current_state` transition)
- `ERR_IMMUTABLE_AUDIT_LOG` (403 — attempted mutation of `audit_merkle_log`, R30)

### 9.4 `complaints.current_state` State Machine Transition Matrix

| From State | Allowed To State(s) | Required Role | Mandatory Gate |
| :--- | :--- | :--- | :--- |
| `STAGED` / `LEGACY_STAGED` | `REGISTERED` | `CLERK`, `COUNSEL` | Valid `help_form_id` / `legacy_qr_barcode` |
| `REGISTERED` | `PRELIMINARY_INQUIRY`, `AWAITING_HC_TAXATION` | `COUNSEL` | `coi_attestation_signed_at IS NOT NULL` |
| `AWAITING_HC_TAXATION` | `PRELIMINARY_INQUIRY`, `CLOSED_NO_PRIMA_FACIE` | `COUNSEL`, `SUPERVISOR` | High Court taxing officer ruling logged |
| `PRELIMINARY_INQUIRY` | `IHADR_ACTIVE`, `AWAITING_SUPERVISOR` | `COUNSEL` | Never skip `AWAITING_SUPERVISOR` to close/prosecute |
| `IHADR_ACTIVE` | `CLOSED_RECONCILED`, `AWAITING_SUPERVISOR` | `MEDIATOR` | Binary outcome (`SETTLED` vs. `IMPASSE`) + bilateral ledger check |
| `AWAITING_SUPERVISOR` | `AWAITING_COMMISSION_SITTING`, `CLOSED_NO_PRIMA_FACIE`, `TRIBUNAL_PROSECUTION` | `SUPERVISOR` | Maker-Checker MFA approval (R39) |
| `AWAITING_COMMISSION_SITTING` | `TRIBUNAL_PROSECUTION`, `CLOSED_NO_PRIMA_FACIE` | `COMMISSIONER` | Quorum $\ge 3$ `quorum_commissioner_subs` (R32) |
| `TRIBUNAL_PROSECUTION` | `DT_SETTLED`, `DT_CONVICTED`, `DT_WITHDRAWN`, `DT_ABATED`, `DT_ACQUITTED` | `PROSECUTOR` / DT Webhook | Verified DT disposition order |
| `CLOSED_NO_PRIMA_FACIE`, `DT_ABATED` | `PRELIMINARY_INQUIRY` | `SUPERVISOR` | Sets `reopened_from_complaint_id` (R22) |

### 9.5 Canonical Identifiers, Timezones & Zero-Float Money
- **Identifier Regex Pins**:
  - Complaint Reference: `^ACC/\d{4}/\d{5}$` (e.g., `ACC/2026/00417`)
  - Master Syndicate Docket: `^MASTER-ACC/\d{4}/\d{3}$` (e.g., `MASTER-ACC/2026/001`)
  - Legacy Folder QR Barcode: `^ACC-LEG-\d{4}-\d{5}$` (e.g., `ACC-LEG-2025-00134`)
  - LSK Advocate Roll Number: `^P\.105/\d{4,6}/\d{2}$` (e.g., `P.105/14820/19`)
  - CoGS Serial Number: `^COGS-\d{4}-\d{5}$` (e.g., `COGS-2026-00097`)
  - Protected Whistleblower Token: `^INF-\d{4}-\d{3}$` (e.g., `INF-2026-042`)
- **Timezone Contract**: Store all `TIMESTAMPTZ` in UTC, serialize on wire as RFC 3339 (`2026-12-01T09:15:00Z`), and format for human notices/UI/watermarks in `Africa/Nairobi` (`EAT`, `+03:00`).
- **Zero-Float Money Rule**: NEVER use `float32`/`float64` (Go), `f32`/`f64` (Rust), or JS `number` arithmetic for KES/FX amounts. Pass amounts as exact decimal strings (`"24794270.00"`) across OpenAPI/gRPC, using `shopspring/decimal` in Go and `rust_decimal` in Rust.

### 9.6 Language-Specific Mandatory Rules
- **Go (`services/core-go`)**:
  - **RLS Wrapper**: Every DB operation touching `ihadr_mediation_notes` or scoped tables MUST use `db.WithRLSContext(ctx, pool, claims, func(tx pgx.Tx) error)` in `services/core-go/internal/db/rls_tx.go`, executing `SET LOCAL app.user_role = $1`.
  - **Temporal Determinism**: Inside `internal/workflows/*.go`, NEVER call `time.Now()`, `uuid.New()`, `math/rand`, or `http.Get()`. Use ONLY `workflow.Now(ctx)`, `workflow.NewTimer(ctx, ...)`, `workflow.SideEffect(...)`, and `workflow.ExecuteActivity(...)`.
  - **Canonical Task Queues**: `ACCMIS_STATUTORY_HIGH_PRIORITY` (CoGS & Crisis alerts), `ACCMIS_INTAKE_STANDARD` (intake & notifications), `ACCMIS_ARCHIVAL_LOW` (OAIS SIPs).
- **Rust (`services/crypto-vault-rust`)**:
  - Maintain `#![forbid(unsafe_code)]` in `src/main.rs` and `[lints.rust] unsafe_code = "forbid"` in `Cargo.toml`.
  - Maintain `.cargo/config.toml` with `global-min-publish-age = "3 days"`.
  - Wrap raw evidence/tile buffers in `core::mem::DropGuard` so plaintext bytes are zeroed on drop. Never call `.unwrap()` in production code.
  - **Typst Templates (`templates/`)**: `sec106b_certificate.typ`, `cogs_certificate.typ`, `cogs_refusal.typ`, `s53_notice.typ`, `affidavit_of_charge.typ`, `kenya_gazette.typ`.
- **Next.js 16.4.6 (`web-portal`)**:
  - Use `src/proxy.ts` (NEVER `middleware.ts` — deprecated/removed in Next.js 16).
  - Always `await params`, `await searchParams`, `await cookies()`, and `await headers()`.
  - Keep all `/(workbench)/*`, `/(counter)/*`, `/(advocate)/*`, and CoGS verification routes dynamic with `Cache-Control: no-store`.
  - Never write ad-hoc hex colors or raw `fetch()`; use `src/styles/tokens.css` and `src/lib/api-client.ts`.
- **OPA ABAC Contract (`infra/opa/ethical_wall.rego`)**:
  - Input JSON: `{ "subject": { "sub": string, "role": string, "acr": string }, "resource": { "security_tier": string, "ethical_wall_panel_subs": string[], "break_glass_approver_sub": string } }`
  - Output JSON: `{ "allow": bool, "reason": string }`
- **Healthchecks**: Every service (`core-go-api`, `crypto-vault-rust`, `ai-voice-python`, `web-portal`) MUST expose `GET /healthz` (immediate `200 OK`) and `GET /readyz` (verifies active dependency connections).
- **Read-Only Auto-Generated Paths (NEVER EDIT MANUALLY)**:
  - `services/core-go/internal/db/sqlcgen/*`
  - `services/core-go/internal/vaultpb/*`
  - `web-portal/src/types/generated/*`

### 9.7 Offline AI Bootstrap, Keycloak Personas & Live Demo Runbook
- **Offline AI Bootstrap**: Run `scripts/bootstrap_models.sh` while online to pre-populate `/models` (`ai_models_cache` volume) with `faster-whisper` (`large-v3-turbo` INT8), `BAAI/BGE-M3`, and `Piper TTS` (`en_GB` / `sw_CD` voices) before running with `HF_HUB_OFFLINE=1`.
- **Keycloak Seed Personas (`infra/keycloak/realm-accmis.json`)**:
  `clerk_nairobi`, `counsel_kamau`, `prosecutor_wanjiku`, `mediator_otieno`, `supervisor_mutua`, `commissioner_chair`, `advocate_p105_14820`, `citizen_kenya`.
- **Demo Time-Travel & Agency Simulator**:
  - `POST /api/v1/demo/advance-clock` (active only when `ENV=demo`) fast-forwards Temporal 14-day s.53 timers and Safe-Harbor installment schedules live on stage.
  - `services/core-go/internal/acl/simulator.go` + `AgencySimulatorDrawer.tsx` trigger 1-click inbound `DTC 134/19` LSK/DT suspension webhooks, `s.62` High Court stay orders, and `gobreaker` DLQ fault-injection demos.

---

## 10. SQUAD OWNERSHIP, DEVELOPMENT COMMANDS & GIT HYGIENE

| Squad Role | Owned Directories & Deliverables |
| :--- | :--- |
| **Data Person 1** | `db/` (`migrations/`, `queries/`, `seed/`), `infra/patroni/`, `infra/backup/`, `tests/fitness_invariants_test.go` |
| **Data Person 2** | `services/ai-voice-python/`, `scripts/bootstrap_models.sh`, `scripts/generate_synthetic_receipts.py` |
| **Software Dev 1** | `services/core-go/`, `contracts/openapi/accmis-v1.yaml`, `infra/kong/`, `infra/keycloak/`, `infra/opa/`, `tests/temporal_timetravel_test.go` |
| **Software Dev 2** | `web-portal/`, `services/crypto-vault-rust/`, `contracts/proto/vault.proto`, `infra/openbao/` |

### Canonical Makefile Commands
```bash
make up               # Start Postgres 18.7, Valkey 8.1.1, NATS, SeaweedFS, OpenBao, Keycloak, Temporal, Kong & services
make migrate          # Apply PostgreSQL 18.7 DDL migrations & quarterly materialized views
make seed             # Load Kenyan baseline (47 counties, Q1 FY26/27 KPIs, DTC 134/19 & 22/20)
make codegen          # Run sqlc (Go), protoc (Go/Rust gRPC), and openapi-typescript (Next.js 16)
make lint             # Run go vet/golangci-lint, cargo clippy, ruff, and eslint/tsc
make test-invariants  # Run all 14 mandatory CI Architecture Fitness Gates
make test-temporal    # Run Temporal v1.32.2 time-travel workflow tests
make demo-reset       # Wipe transient demo mutations and restore exact Q1 baseline in <5s
```

### Git Hygiene
- Use Conventional Commits referencing exact capability IDs: `feat(R07): implement s.106B CDR sanitizer and WORM lock`.
- `.gitignore` MUST block `.env`, `models/`, `*.onnx`, `*.safetensors`, `*.bin`, `*.sip.tar`, `*.pdf` test outputs, and `coverage.out`.
