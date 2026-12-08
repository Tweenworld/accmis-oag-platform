-- ACCMIS SLICE 2B � DEMO SEPARATION & CoGS TOKEN STORAGE � POSTGRESQL 18.x
-- Schema only. Demo rows live in db/seeds/demo/ and are applied only via `make seed-demo`
-- (DEMO_MODE=true, ENV != production).
-- Idempotent: every statement is safe to run on an empty database and to re-run.

BEGIN;

-- =============================================================================
-- 1. is_demo FOR THE REMAINING TABLES THAT CAN HOLD SAMPLE ROWS
--    006 added is_demo to help_forms, complaints, complaint_allegations,
--    evidence_objects, recovery_ledger_entries, ihadr_mediation_notes,
--    cogs_requests and advocates. These four tables also held baseline
--    sample rows (staff personas, DTC sanctions, conflict declarations,
--    outreach KPI rows), so they need the same flag.
-- =============================================================================
ALTER TABLE staff_officers          ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE advocate_sanctions      ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE officer_conflict_registry ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE outreach_events         ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_staff_officers_demo      ON staff_officers (is_demo) WHERE is_demo;
CREATE INDEX IF NOT EXISTS idx_advocate_sanctions_demo  ON advocate_sanctions (is_demo) WHERE is_demo;
CREATE INDEX IF NOT EXISTS idx_outreach_events_demo     ON outreach_events (is_demo) WHERE is_demo;

-- =============================================================================
-- 2. STORED QR TOKEN FOR SERIAL-ONLY VERIFICATION (R08)
--    VerifyCoGSQRToken takes the CBOR Base45 token, not a serial. A serial
--    lookup on a signed row can only be checked against the vault if the token
--    that was signed is persisted alongside the certificate. Null means "no
--    token on file" and the row is treated as unsigned (not_checked).
--    The column is additive and does not change existing rows.
-- =============================================================================
ALTER TABLE cogs_requests ADD COLUMN IF NOT EXISTS qr_cbor_base45_token TEXT;

COMMIT;
