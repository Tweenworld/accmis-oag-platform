# ACCMIS — Advocates Complaints Commission Management Information System

ACCMIS registers complaints against advocates, enforces statutory Section 53 timelines, seals evidence under Evidence Act Cap 80 s.106B, isolates confidential IHADR mediation notes with PostgreSQL `FORCE ROW LEVEL SECURITY` and envelope encryption, tracks direct party-to-party restitution without holding client funds, and issues/verifies Certificates of Good Standing with dual classical + post-quantum signatures.

---

## The Problem We Are Solving

A complainant often lives far from Nairobi, knows the lawyer only by a name and a building, and has no safe way to prove what was filed. A paper register loses folders, forgets fourteen-day deadlines when an officer goes on leave, and cannot show in court exactly when a notice was served. A settlement conversation cannot succeed if what is said in mediation can reach the prosecutor, and the Commission must never look like it is holding a complainant's money. An honest advocate should not wait weeks for a certificate, while a faked certificate should be detectable and a published statistic should not identify a complainant.

ACCMIS addresses each of those failures in one system: bilingual remote filing with a crisis guard, fuzzy advocate search without a roll number, a durable fourteen-day clock, provable service, count-by-count replies with protected informants, a closed mediation room, maker-checker decisions, an immutable audit chain, direct party-to-party restitution, verifiable certificates, and small-cell-suppressed public statistics. The plain-language walkthrough is in [docs/how-the-system-works-plain-language.md](docs/how-the-system-works-plain-language.md).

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

See [docs/how-the-system-works.md](docs/how-the-system-works.md) for the full technical architecture and [docs/how-the-system-works-plain-language.md](docs/how-the-system-works-plain-language.md) for the plain-language stakeholder guide.
