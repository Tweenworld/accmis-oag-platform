# ACCMIS — Advocates Complaints Commission Management Information System

ACCMIS registers complaints against advocates, enforces statutory Section 53 timelines, seals evidence under Evidence Act Cap 80 s.106B, isolates confidential IHADR mediation notes with PostgreSQL `FORCE ROW LEVEL SECURITY` and envelope encryption, tracks direct party-to-party restitution without holding client funds, and issues/verifies Certificates of Good Standing with dual classical + post-quantum signatures.

---

## Video Walkthrough

A **9 min 10 s** screen recording of the local demonstration environment at `http://localhost:3000`, using synthetic data only. The screens it visits are also captured as stills in [Demo Screens](#demo-screens) below.

[![Play the ACCMIS video walkthrough](media/Screenshot%202026-12-11%20122835.png)](media/ACCMIS-Video-Walkthrough.mp4)

<video src="media/ACCMIS-Video-Walkthrough.mp4" poster="media/Screenshot%202026-12-11%20122835.png" controls preload="metadata" width="860"></video>

*Click the still to play, or open [`media/ACCMIS-Video-Walkthrough.mp4`](media/ACCMIS-Video-Walkthrough.mp4) (about 38 MB). GitHub removes embedded players from READMEs, so use one of those two links there. If repository size matters, move the recording to release assets or object storage and update this link.*

---

## The Problem We Are Solving

A complainant often lives far from Nairobi, knows the lawyer only by a name and a building, and has no safe way to prove what was filed. A paper register loses folders, forgets fourteen-day deadlines when an officer goes on leave, and cannot show in court exactly when a notice was served. A settlement conversation cannot succeed if what is said in mediation can reach the prosecutor, and the Commission must never look like it is holding a complainant's money. An honest advocate should not wait weeks for a certificate, while a faked certificate should be detectable and a published statistic should not identify a complainant.

ACCMIS addresses each of those failures in one system: bilingual remote filing with a crisis guard, fuzzy advocate search without a roll number, a durable fourteen-day clock, provable service, count-by-count replies with protected informants, a closed mediation room, maker-checker decisions, an immutable audit chain, direct party-to-party restitution, verifiable certificates, and small-cell-suppressed public statistics. The plain-language walkthrough is in [docs/how-the-system-works-plain-language.md](docs/how-the-system-works-plain-language.md) (also available as a [PDF](docs/how-the-system-works-plain-language.pdf)).

---

## What ACCMIS Does & How It Is Built

- **Zero-Trust BFF & Role Isolation**: Browsers talk only to `web-portal` (`:3000`) via same-origin `/api/v1/*` and `/api/auth/*`. Sessions live in **Valkey** under an opaque `__Host-accmis_sid` / `accmis_sid` cookie; the browser never receives Keycloak tokens, database credentials, or internal service addresses. Both the BFF and `core-go-api` enforce a `1 MiB` JSON body cap (`MAX_JSON_BODY_BYTES`).
- **Kernel Row-Level Security & Envelope Encryption**: `core-go-api` connects strictly as `accmis_app_user` (`NOSUPERUSER NOBYPASSRLS`) via `db.WithRLSContext`. IHADR mediation notes are encrypted per note (256-bit DEK, AES-256-GCM with length-prefixed AAD) and wrapped via OpenBao Transit (`ihadr-notes`, scoped non-root `OPENBAO_IHADR_TOKEN`); non-mediators receive a uniform `403` from the API and a `"Restricted"` UI panel with no count or hint.
- **Cryptographic part (`crypto-vault-rust`)**: Rust 1.100 (`#![forbid(unsafe_code)]`) over mTLS gRPC (`:50051`) performs CDR sanitization, `Ed25519` + `ML-DSA-65` CoGS signing/verification, whistleblower redaction (`INF-YYYY-NNN`), `512×512` DLP watermarked tiles, K-anonymity ($k \ge 5$) scorecard scrubbing, and OAIS archival packaging.
- **Vertical Slices**: Core legal workflows (Slices 1–3c: public intake/tracker/CoGS/scorecard, BFF auth, counter triage, Section 53 advocate replies, and IHADR mediation) were built as complete vertical slices, each with its own database migration, API, UI, and SQL/Go/browser tests. The heavy offline AI worker (`ai-voice-python`) stays isolated on `accmis_ai_net` so core services remain fast and self-contained.

---

## Local Replication 

### 1. Prerequisites
- Docker Desktop (8+ GB RAM allocated)
- Git Bash / WSL (or Windows PowerShell using the `.ps1` scripts in `scripts/`)
- Free ports: `3000`, `8000`, `8025`, `8080`, `8443`

### 2. Generate Mutual-TLS Vault Certificates
```bash
bash ./scripts/gen-dev-tls.sh
# Windows PowerShell: .\scripts\gen-dev-tls.ps1
```

### 3. Configure Demo Environment Variables
Create `.env` (git-ignored) or export before starting:
```env
ENV=demo
DEMO_MODE=true
NEXT_PUBLIC_DEMO_MODE=true
AUTH_BFF_ENABLED=true
DEMO_LOGIN_PASSPHRASE=choose-a-passphrase-12
DEMO_PERSONA_PASSWORD=choose-a-password-12
OPENBAO_IHADR_TOKEN=dev_openbao_ihadr_notes_token
```

### 4. Build, Start, Bootstrap & Seed
Do **not** build or start `ai-voice-python` (it pulls multi-GB CUDA PyTorch wheels not required for core case flows):
```bash
docker compose build crypto-vault-rust core-go-api core-go-worker web-portal
docker compose up -d postgres valkey nats seaweedfs openbao temporal keycloak opa crypto-vault-rust core-go-api core-go-worker kong mailpit web-portal
```
Run the idempotent bootstrap (`keycloak_iam` DB, `accmis_app_user` password, SeaweedFS bucket, OpenBao Transit `ihadr-notes` key + scoped non-root token, and demo persona passwords/subs):
```bash
bash ./scripts/init-stack.sh
# Windows PowerShell: .\scripts\init-stack.ps1
```
Load reference data, load the synthetic demo baseline, and sign `COGS-DEMO-VALID-001` via the live vault:
```bash
make seed
DEMO_MODE=true make seed-demo

# Sign demo CoGS certificate against live vault mTLS
cd services/core-go && DEMO_MODE=true ENV=demo go run ./cmd/demoseed
```

### 5. Verify in Browser (`http://localhost:3000`)
- **Public**: `/` (gateway), `/intake` (bilingual filing + `1199` crisis guard), `/verify` (test `COGS-DEMO-VALID-001`, `COGS-DEMO-UNSIGNED-001`), `/track`, `/kpis`.
- **Workstations (`/sign-in`)**: enter `DEMO_LOGIN_PASSPHRASE` and sign in as `demo-clerk` (`/triage`), `demo-advocate` (`/reply`, roll `P.105/90001/26`), `demo-counsel` (`/cases` — `"Restricted"` mediation), `demo-mediator` (`/cases` — creates/decrypts IHADR notes on `ACC/2026/03501`), or `demo-supervisor` (`/cases`).

> **Exposing a live demo URL beyond `localhost`:** Expose only port `3000` with an HTTPS tunnel (e.g., `cloudflared tunnel --url http://127.0.0.1:3000`), add the tunnel origin to `APP_ORIGINS`, and recreate `web-portal`. `demo-login` works over the tunnel; OIDC browser redirects require Keycloak (`8080`) on a public HTTPS URL as well.

---

## Demo Screens

These screenshots come from the running local stack at `http://localhost:3000`. Every person, reference number, amount, and certificate shown is synthetic demonstration data; nothing here is a real complainant or a real advocate. The [video walkthrough](#video-walkthrough) above shows the same environment in motion.

### 1. Public gateway — `/`

![ACCMIS public home page with the Office of the Attorney General · Advocates Complaints Commission header](media/Screenshot%202026-12-11%20122835.png)

The citizen entry point. It carries the **Office of the Attorney General · Advocates Complaints Commission** header and four large actions: **File a complaint**, **Track a complaint**, **Verify a Certificate of Good Standing**, and the **Quarterly scorecard**, plus the free `1199` / `999` urgent-help line and the staff sign-in link.

### 2. Verify a certificate — `/verify`

![Verify a Certificate of Good Standing screen with a certificate serial or QR code field](media/Screenshot%202026-12-11%20122951.png)

The public verifier takes the serial printed on the certificate (placeholder `COGS-2026-00097`) or a scanned QR code. Pressing **Check certificate** calls the public verification endpoint, which returns `valid`, `expired`, `sanctioned`, or `not_found` together with the Ed25519 and ML-DSA signature results.

### 3. Track a complaint — `/track`

![Track a complaint screen asking for a complaint reference and the 10-character tracking code](media/Screenshot%202026-12-11%20123106.png)

A complainant enters the **complaint reference** from their receipt (for example `ACC/2026/00118`) and the **10-character tracking code** (for example `W6FZ-KQ63-79`). The response shows only the current stage, the stage entry time, and the next step — never the case details or the people involved.

### 4. Staff and advocate sign-in — `/sign-in`

![Demonstration sign-in with a shared passphrase field and role cards for clerk, counsel, supervisor, advocate and mediator](media/Screenshot%202026-12-11%20122749.png)

One shared demonstration passphrase and five role cards: **Counter clerk**, **State Counsel**, **Supervisor**, **Advocate**, and **Mediator**. Each card opens the workspace for that role (`/triage`, `/cases`, or `/reply`). The page is explicitly marked `DEMO ONLY` and never accepts or displays a real password.

### 5. Advocate reply — `/reply`

![Advocate reply screen for ACC/2026/00118 showing the Section 53 deadline, redacted narrative and a count-by-count position](media/Screenshot%202026-12-11%20122654.png)

Signed in as `demo-advocate`, the served complaint `ACC/2026/00118` is listed automatically. The screen shows the Section 53 clock (served **8 Dec 2026, 15:28 EAT**; due **22 Dec 2026, 15:28 EAT**), the alleged principal of **KES 150,000.00**, the count-by-count position for `WITHHOLDING_FUNDS`, and the whistleblower-protected narrative reduced to `REDACTED` with an `INF-2026-901` token. Replies are append-only versions.

### 6. Counsel workbench — `/cases`

![Counsel workbench showing a case list, evidence key field, complaint UUID and a restricted case file](media/Screenshot%202026-12-11%20121900.png)

The State Counsel workbench lists assigned cases, accepts the **evidence key** (`seaweed_worm_key` from the seal receipt) and the **complaint UUID**, and opens a **Restricted** case file. Documents are only reachable through that sealed evidence key; there is no raw download path.

### 7. Recording service of a Section 53 notice

![Section 53 service recording form with date, service method, proof reference and a maker-checker approval panel](media/Screenshot%202026-12-11%20122037.png)

Below the case file, counsel records **how and when the Section 53 notice was served**: date and time in EAT, service method, proof reference, and a confirmation checkbox. The maker-checker panel explains that approval needs a second security step and that the current `COUNSEL` token will be refused by the server.

### 8. Supervisor approval (maker-checker)

![Supervisor approval panel with Approve, Return without approval, and review notes](media/Screenshot%202026-12-11%20122100.png)

The decision cannot be closed or referred unilaterally. A supervisor either **Approves** or **Returns without approval**, with review notes. The server enforces the same rule, so a hidden or replayed button cannot bypass it.

### 9. Mediator — the "Without Prejudice" mediation room

![Mediator workbench with an Enter Without Prejudice room button](media/Screenshot%202026-12-11%20122334.png)

Signed in as `demo-mediator`, the workbench shows a **Signed in as: Demo Mediator** badge and an **Enter Without Prejudice room** action. Mediation notes are sealed behind database row-level security and per-note envelope encryption; only `MEDIATOR` (write) and `AUDITOR` (read) roles can reach them.

### 10. Mediator sees the same file, without counsel powers

![Mediator view showing that Section 53 service is restricted to counsel and that maker-checker approval is refused for a mediator token](media/Screenshot%202026-12-11%20122409.png)

The same case opened by a mediator shows the correct refusal text: **only State Counsel or a Supervisor may record Section 53 service**, and the maker-checker block reports that the `MEDIATOR` token cannot approve. This is role isolation shown from the user's side, matching the database policy behind it.

---

## Verification Gates

```bash
# Go static checks, unit tests, and linter
cd services/core-go && go vet ./... && go test ./... && golangci-lint run ./...

# Database RLS & isolation suites (against running Postgres)
# tests/sql/slice1_hardening_test.sql, slice3b_advocate_reply_test.sql, slice3c_ihadr_notes_test.sql

# Web portal gates (against running web-portal + Valkey)
cd web-portal && npm run typecheck && npm run lint && npm run build
docker compose exec -T -e PORTAL_URL=http://127.0.0.1:3000 web-portal npm run check:headers
docker compose exec -T -e PORTAL_URL=http://127.0.0.1:3000 web-portal npm run check:bundles
docker compose exec -T -e PORTAL_URL=http://127.0.0.1:3000 web-portal npm run test:bff
```

---

## How We Approached It & Challenges Encountered

**Approach.** We built the platform in vertical slices, each ending in a demonstrable path with its own database migration, API, UI, and tests. Role isolation is enforced in the database (`FORCE ROW LEVEL SECURITY`, append-only triggers, grants), not only in the API or UI. Anything that cannot be verified fails closed and says so, and demonstration data is separated from production by construction rather than by label.

**Challenges and how they were tackled:**
- **Browser token exposure** → replaced with a server-side BFF and an opaque Valkey session cookie; the browser never receives staff tokens or database credentials.
- **Cacheable staff pages** → a catch-all security boundary (`src/proxy.ts`) plus a filesystem-discovering `check:headers` gate; dynamic and staff routes are `Cache-Control: no-store`.
- **Spoofed client IPs bypassing rate limits** → forwarding headers are trusted only when the direct peer is a configured trusted proxy (`TRUSTED_PROXY_CIDRS`).
- **Demo data polluting real totals** → reference data, synthetic demo rows, demo personas, and `COGS-DEMO-*` serials are separated and filtered, with production startup guards.
- **Leaking whether mediation notes exist** → role checks run before body validation, so unauthorized callers get an identical `403` regardless of payload or note existence, backed by database RLS and per-note envelope encryption.
- **Sequence collisions after seeding** → `NO CYCLE` sequences aligned with `GREATEST(setval(...))`.
- **Heavy/offline AI blocking core work** → the Python worker is isolated on `accmis_ai_net` with zero DB credentials and no internet; core filing, notices, mediation, certificates, and statistics run without it.
- **Offline counter replay** → IndexedDB queue plus `X-Idempotency-Key` so a reconnect does not create duplicate filings.
- **Restricted documents being downloaded** → watermarked `512×512` canvas tiles and dual-custody exports replace raw PDF downloads.
- **Low-connectivity builds** → removed external BuildKit directives, capped Rust build jobs, and removed the need for external npm Redis packages with a zero-dependency RESP2 client.

---

## Current Status & What Is Next

- **Implemented (Slices 1–3c)**: Public intake, tracking, post-quantum CoGS verification, K-anonymity scorecard, Valkey BFF sessions, offline counter triage, Section 53 advocate replies with whistleblower redaction, and OpenBao Transit envelope-encrypted IHADR mediation notes. Slice 3c is implemented with SQL/Go tests but its changes are still pending commit.
- **AI Worker (`services/ai-voice-python`)**: Speech-to-Text (`Faster-Whisper`), TTS (`Piper`), OCR forensics (`Docling`/`PaddleOCR`), and embeddings (`BGE-M3`) are implemented in code as an offline NATS JetStream worker on `accmis_ai_net`, but **intentionally stopped** in the local Compose demo. Without it, all core legal workflows run normally and unbacked AI calls degrade cleanly with `503`.
- **Missing for Full Production**:
  1. **Slice 3d AI HTTP/NATS Bridge**: `/api/v1/ai/voice-intake`, `/api/v1/ai/receipt-ocr`, `/api/v1/ai/jobs/{id}`, and `ai_jobs` tables.
  2. **Live External Agency Integrations**: Live eCitizen, Judiciary e-Filing, LSK/Tribunal webhooks, and carrier USSD/SMS gateways (currently simulated locally).
  3. **Production KMS, WORM & MFA**: Persistent auto-unseal OpenBao/HSM (replacing `server -dev`), Object-Lock S3 storage for 25-year WORM retention (replacing SeaweedFS `3.85`), RFC 3161 TSA (`VAULT_TSA_URL`), and WebAuthn/OTP `acr = "mfa"` enforcement.

---

## Documentation

| Document | Read online | Download |
| :--- | :--- | :--- |
| Technical architecture and engineering record (8 pages) | [how-the-system-works.md](docs/how-the-system-works.md) | [PDF](docs/how-the-system-works.pdf) |
| Plain-language stakeholder guide (10 pages) | [how-the-system-works-plain-language.md](docs/how-the-system-works-plain-language.md) | [PDF](docs/how-the-system-works-plain-language.pdf) |

Both PDFs were generated from the Markdown sources listed beside them, so the two formats carry the same content. For a walk through the running system instead of the written description, start with the [video walkthrough](#video-walkthrough) at the top of this file.
