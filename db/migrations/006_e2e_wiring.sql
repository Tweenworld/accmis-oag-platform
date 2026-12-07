-- ACCMIS E2E WIRING — POSTGRESQL 18.x
-- Schema only. Demo rows live in db/seeds/demo/ and are applied only when DEMO_MODE=true.
-- Idempotent: every statement is safe to re-run (IF NOT EXISTS / ADD COLUMN IF NOT EXISTS /
-- CREATE OR REPLACE / guarded DO blocks).

BEGIN;

-- =============================================================================
-- 0. ROLE SETTING HELPER
--    The e2e contract names the per-transaction setting `app.current_role`; the
--    001 policy used `app.user_role`. One helper accepts either so both the old
--    WithRLSContext and any new caller behave identically, and the IHADR firewall
--    keeps returning zero rows to COUNSEL/PROSECUTOR.
-- =============================================================================
CREATE OR REPLACE FUNCTION accmis_current_role()
RETURNS TEXT
LANGUAGE sql
STABLE
AS $$
    SELECT COALESCE(
        NULLIF(current_setting('app.current_role', true), ''),
        NULLIF(current_setting('app.user_role', true), ''),
        ''
    );
$$;

-- =============================================================================
-- 1. TRANSACTIONAL OUTBOX (R02/R19 reliability)
--    A complaint and its deadline-workflow intent commit together; the relay starts
--    Temporal afterwards and treats "already started" as success.
-- =============================================================================
CREATE TABLE IF NOT EXISTS outbox (
    outbox_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    aggregate_id    UUID NOT NULL,
    kind            VARCHAR(64) NOT NULL,
    payload_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    attempts        INT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error      TEXT,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at    TIMESTAMPTZ,
    CONSTRAINT outbox_published_after_created
        CHECK (published_at IS NULL OR published_at >= created_at)
);

CREATE INDEX IF NOT EXISTS idx_outbox_pending
    ON outbox (next_attempt_at)
    WHERE published_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_outbox_one_live_per_kind
    ON outbox (aggregate_id, kind)
    WHERE published_at IS NULL;

-- =============================================================================
-- 2. IDEMPOTENCY KEYS (R44/Web)
--    Same key + same body replays the stored response; same key + different body is 422;
--    an in-flight duplicate is 409. Actor is the verified token subject, or the
--    canonical "anonymous:<request fingerprint>" bucket for unauthenticated intake.
-- =============================================================================
CREATE TABLE IF NOT EXISTS idempotency_keys (
    actor_sub      VARCHAR(160) NOT NULL,
    key            VARCHAR(200) NOT NULL,
    request_sha256 CHAR(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    status         VARCHAR(16) NOT NULL DEFAULT 'IN_PROGRESS'
        CHECK (status IN ('IN_PROGRESS', 'COMPLETED')),
    response_status INT CHECK (response_status IS NULL OR response_status BETWEEN 100 AND 599),
    response_json  JSONB,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (actor_sub, key),
    CONSTRAINT idempotency_completed_has_response
        CHECK (status <> 'COMPLETED' OR (response_status IS NOT NULL AND response_json IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS idx_idempotency_keys_expiry ON idempotency_keys (expires_at);

-- =============================================================================
-- 3. ASYNCHRONOUS AI JOBS (R11/R18)
--    POST returns 202 + job_id; a durable consumer writes results here. No HTTP request
--    ever waits on the Python worker.
-- =============================================================================
CREATE TABLE IF NOT EXISTS ai_jobs (
    job_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    kind          VARCHAR(32) NOT NULL CHECK (kind IN ('VOICE_INTAKE', 'RECEIPT_OCR', 'SEMANTIC_EMBED')),
    status        VARCHAR(16) NOT NULL DEFAULT 'QUEUED'
        CHECK (status IN ('QUEUED', 'RUNNING', 'SUCCEEDED', 'FAILED')),
    submitted_by  VARCHAR(160) NOT NULL,
    failure_code  VARCHAR(64),
    result_json   JSONB,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at  TIMESTAMPTZ,
    CONSTRAINT ai_jobs_completed_has_status
        CHECK ((status IN ('SUCCEEDED', 'FAILED')) = (completed_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS idx_ai_jobs_submitted_by ON ai_jobs (submitted_by, created_at DESC);

CREATE TABLE IF NOT EXISTS ai_processed_completions (
    completion_id VARCHAR(128) PRIMARY KEY,
    job_id        UUID NOT NULL REFERENCES ai_jobs(job_id) ON DELETE CASCADE,
    processed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- RLS: a job is visible to the actor who submitted it and to staff roles; never to
-- another citizen. FORCE keeps the table owner path subject to the same policy.
ALTER TABLE ai_jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE ai_jobs FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS ai_jobs_owner_or_staff ON ai_jobs;
CREATE POLICY ai_jobs_owner_or_staff
    ON ai_jobs
    FOR ALL
    USING (
        submitted_by = current_setting('app.actor_sub', true)
        OR accmis_current_role() IN (
            'CLERK', 'COUNSEL', 'PROSECUTOR', 'MEDIATOR',
            'SUPERVISOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN'
        )
    )
    WITH CHECK (
        submitted_by = current_setting('app.actor_sub', true)
        OR accmis_current_role() IN (
            'CLERK', 'COUNSEL', 'PROSECUTOR', 'MEDIATOR',
            'SUPERVISOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN'
        )
    );

-- =============================================================================
-- 4. MAKER–CHECKER APPROVALS (R39)
--    The separation of duties is a database constraint, not only a handler check.
-- =============================================================================
CREATE TABLE IF NOT EXISTS case_approvals (
    approval_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id       UUID NOT NULL REFERENCES complaints(complaint_id),
    maker_sub          VARCHAR(160) NOT NULL,
    checker_sub        VARCHAR(160),
    target_disposition VARCHAR(48) NOT NULL CHECK (target_disposition IN (
        'CLOSED_NO_PRIMA_FACIE', 'TRIBUNAL_PROSECUTION', 'REFER_TO_IHADR',
        'ISSUE_S53_ORDER', 'APPROVE_SUA_SPONTE'
    )),
    required_role      VARCHAR(32) NOT NULL DEFAULT 'SUPERVISOR'
        CHECK (required_role IN ('SUPERVISOR', 'COMMISSIONER')),
    required_acr       VARCHAR(32) NOT NULL DEFAULT 'mfa',
    decision           VARCHAR(16) NOT NULL DEFAULT 'PENDING'
        CHECK (decision IN ('PENDING', 'APPROVED', 'REJECTED')),
    decided_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT case_approvals_maker_is_not_checker
        CHECK (checker_sub IS NULL OR checker_sub <> maker_sub),
    CONSTRAINT case_approvals_decided_needs_checker
        CHECK (decision = 'PENDING' OR (checker_sub IS NOT NULL AND decided_at IS NOT NULL))
);

-- At most one open recommendation per case.
CREATE UNIQUE INDEX IF NOT EXISTS idx_case_approvals_open_per_case
    ON case_approvals (complaint_id)
    WHERE decision = 'PENDING';

ALTER TABLE case_approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE case_approvals FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS case_approvals_staff_only ON case_approvals;
CREATE POLICY case_approvals_staff_only
    ON case_approvals
    FOR ALL
    USING (accmis_current_role() IN (
        'COUNSEL', 'PROSECUTOR', 'SUPERVISOR', 'COMMISSIONER', 'AUDITOR'
    ))
    WITH CHECK (accmis_current_role() IN (
        'COUNSEL', 'PROSECUTOR', 'SUPERVISOR', 'COMMISSIONER'
    ));

-- =============================================================================
-- 5. CUSTOMER IDENTITY PEPPER VERSION
--    help_forms.complainant_id_hash is now HMAC-SHA256(normalised_id, pepper); the
--    version travels with the value so a pepper rotation can be audited.
-- =============================================================================
ALTER TABLE help_forms
    ADD COLUMN IF NOT EXISTS complainant_pepper_key_version SMALLINT NOT NULL DEFAULT 1;

-- =============================================================================
-- 6. SECTION 53 DEADLINE (server-authoritative)
--    complaints.s53_response_deadline_at already exists in 001; it is the single
--    source of truth. The API exposes it as `section53_due_at`. The function makes
--    the calendar rule explicit so counsel can confirm it in one place.
--    Rule implemented (needs counsel confirmation): 14 x 24 hours counted from the
--    first confirmed service of the s.53 notice (s53_notice_served_at), in UTC. This
--    is the same rule PreliminaryInquiryWorkflow uses (serviceTime + 14 days), so the
--    database and the Temporal timer cannot disagree. Weekends and public holidays are
--    NOT excluded. Until service is confirmed the deadline is NULL, never guessed.
-- =============================================================================
CREATE OR REPLACE FUNCTION accmis_section53_deadline(served_at TIMESTAMPTZ)
RETURNS TIMESTAMPTZ
LANGUAGE sql
IMMUTABLE
AS $$
    SELECT served_at + INTERVAL '14 days';
$$;

CREATE OR REPLACE FUNCTION accmis_set_section53_deadline()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.s53_notice_served_at IS NULL THEN
        NEW.s53_response_deadline_at := NULL;
    ELSE
        NEW.s53_response_deadline_at := accmis_section53_deadline(NEW.s53_notice_served_at);
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_set_section53_deadline ON complaints;
CREATE TRIGGER trg_set_section53_deadline
    BEFORE INSERT OR UPDATE OF s53_notice_served_at, s53_response_deadline_at ON complaints
    FOR EACH ROW EXECUTE FUNCTION accmis_set_section53_deadline();

-- =============================================================================
-- 7. DEMO MARKERS
--    Synthetic rows are flagged so the public verifier and the UI can banner them and
--    so a production query can exclude them defensively.
-- =============================================================================
ALTER TABLE help_forms             ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE complaints             ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE complaint_allegations  ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE evidence_objects       ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE recovery_ledger_entries ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE ihadr_mediation_notes  ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE cogs_requests          ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE advocates              ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_complaints_demo ON complaints (is_demo) WHERE is_demo;
CREATE INDEX IF NOT EXISTS idx_cogs_requests_demo ON cogs_requests (is_demo) WHERE is_demo;

-- Registration reference ACC/YYYY/NNNNN. One shared sequence; the year segment is
-- supplied by the caller so the same sequence remains unique across a year boundary.
CREATE SEQUENCE IF NOT EXISTS acc_ref_number_seq
    AS INT
    START WITH 1
    MINVALUE 1
    MAXVALUE 99999
    CYCLE;

GRANT USAGE, SELECT ON SEQUENCE acc_ref_number_seq TO accmis_app_user;

-- =============================================================================
-- 8. ROLE SETTING COMPATIBILITY (policy swap; helper is created in section 0)
-- =============================================================================
DROP POLICY IF EXISTS ihadr_without_prejudice_firewall ON ihadr_mediation_notes;
CREATE POLICY ihadr_without_prejudice_firewall
    ON ihadr_mediation_notes
    FOR ALL
    USING (accmis_current_role() IN ('MEDIATOR', 'AUDITOR'))
    WITH CHECK (accmis_current_role() = 'MEDIATOR');

-- =============================================================================
-- 8b. SCORECARD REFRESH
--     Only the owner of a materialised view may refresh it, and accmis_app_user must
--     not own schema objects. This SECURITY DEFINER function does exactly one thing,
--     with a pinned search_path, and is the only privilege the app role receives.
--     CONCURRENTLY uses idx_mv_quarterly_acc_scorecard_singleton (002) so readers are
--     never blocked.
-- =============================================================================
CREATE OR REPLACE FUNCTION accmis_refresh_quarterly_scorecard()
RETURNS VOID
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
BEGIN
    REFRESH MATERIALIZED VIEW CONCURRENTLY public.mv_quarterly_acc_scorecard;
END;
$$;

REVOKE ALL ON FUNCTION accmis_refresh_quarterly_scorecard() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION accmis_refresh_quarterly_scorecard() TO accmis_app_user;

-- =============================================================================
-- 9. LEAST-PRIVILEGE GRANTS FOR THE APPLICATION ROLE
-- =============================================================================
GRANT SELECT, INSERT, UPDATE ON outbox, idempotency_keys, ai_jobs,
    ai_processed_completions, case_approvals TO accmis_app_user;
GRANT DELETE ON idempotency_keys, ai_processed_completions TO accmis_app_user;

COMMIT;
