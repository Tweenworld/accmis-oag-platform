-- ACCMIS SLICE 3B — RESPONDENT ADVOCATE REPLY (R19, R41)
-- Idempotent: safe to run on an empty database and re-run on the same database.
-- Schema only; zero demo rows.
--
-- Advocate scoping uses the existing per-transaction settings bound by
-- services/core-go/internal/db/rls_tx.go (WithRLSContext): `app.current_role` / `app.user_role`
-- and `app.actor_sub`, plus `app.p105_roll_number`, which WithRLSContext binds from the verified
-- token claim in the same SET LOCAL call. A respondent advocate (role ADVOCATE) sees a complaint
-- only when they are its primary advocate AND Section 53 service has been recorded. Every other
-- role keeps exactly the visibility it had before this migration.

BEGIN;

-- =============================================================================
-- 0. ADVOCATE SCOPE HELPERS
-- =============================================================================
CREATE OR REPLACE FUNCTION accmis_current_p105()
RETURNS TEXT
LANGUAGE sql
STABLE
AS $$
    SELECT COALESCE(NULLIF(current_setting('app.p105_roll_number', true), ''), '');
$$;

-- SECURITY DEFINER so policies on tables other than complaints can ask "is this complaint
-- served on the calling advocate?" without recursing through the complaints policy. It reads
-- only the two columns it needs and returns a boolean.
CREATE OR REPLACE FUNCTION accmis_advocate_sees_complaint(p_complaint_id UUID)
RETURNS BOOLEAN
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
    SELECT EXISTS (
        SELECT 1
        FROM public.complaints c
        JOIN public.advocates a ON a.advocate_id = c.primary_advocate_id
        WHERE c.complaint_id = p_complaint_id
          AND c.s53_notice_served_at IS NOT NULL
          AND public.accmis_current_p105() <> ''
          AND a.p105_roll_number = public.accmis_current_p105()
    );
$$;

REVOKE ALL ON FUNCTION accmis_advocate_sees_complaint(UUID) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION accmis_advocate_sees_complaint(UUID) TO accmis_app_user;
GRANT EXECUTE ON FUNCTION accmis_current_p105() TO accmis_app_user;

-- =============================================================================
-- 1. ADVOCATE ROW SCOPING ON EXISTING CASE TABLES
--    Non-ADVOCATE callers (including transactions that set no role, e.g. public intake and
--    the public tracker) pass the first OR branch and see what they saw before.
--    ADVOCATE callers see only served complaints on their own roll and can never write.
-- =============================================================================
ALTER TABLE complaints ENABLE ROW LEVEL SECURITY;
ALTER TABLE complaints FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS complaints_advocate_scope ON complaints;
CREATE POLICY complaints_advocate_scope
    ON complaints
    FOR ALL
    USING (
        accmis_current_role() <> 'ADVOCATE'
        OR (
            s53_notice_served_at IS NOT NULL
            AND accmis_current_p105() <> ''
            AND EXISTS (
                SELECT 1 FROM advocates a
                WHERE a.advocate_id = complaints.primary_advocate_id
                  AND a.p105_roll_number = accmis_current_p105()
            )
        )
    )
    WITH CHECK (accmis_current_role() <> 'ADVOCATE');

ALTER TABLE complaint_allegations ENABLE ROW LEVEL SECURITY;
ALTER TABLE complaint_allegations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS complaint_allegations_advocate_scope ON complaint_allegations;
CREATE POLICY complaint_allegations_advocate_scope
    ON complaint_allegations
    FOR ALL
    USING (
        accmis_current_role() <> 'ADVOCATE'
        OR accmis_advocate_sees_complaint(complaint_id)
    )
    WITH CHECK (accmis_current_role() <> 'ADVOCATE');

ALTER TABLE help_forms ENABLE ROW LEVEL SECURITY;
ALTER TABLE help_forms FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS help_forms_advocate_scope ON help_forms;
CREATE POLICY help_forms_advocate_scope
    ON help_forms
    FOR ALL
    USING (
        accmis_current_role() <> 'ADVOCATE'
        OR EXISTS (
            SELECT 1 FROM complaints c
            WHERE c.help_form_id = help_forms.help_form_id
              AND accmis_advocate_sees_complaint(c.complaint_id)
        )
    )
    WITH CHECK (accmis_current_role() <> 'ADVOCATE');

-- =============================================================================
-- 2. WHISTLEBLOWER REDACTION TERMS (Cap 79, R28)
--    Terms that must never reach a respondent advocate. They are read server-side only to
--    send to the vault's RedactWhistleblower call and are never returned by any API.
-- =============================================================================
CREATE TABLE IF NOT EXISTS whistleblower_redaction_terms (
    term_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    help_form_id   UUID NOT NULL REFERENCES help_forms(help_form_id),
    term           TEXT NOT NULL CHECK (char_length(btrim(term)) BETWEEN 1 AND 256),
    created_by_sub VARCHAR(160) NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    is_demo        BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (help_form_id, term)
);

CREATE OR REPLACE FUNCTION accmis_redaction_term_inherit_demo()
RETURNS TRIGGER
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
BEGIN
    SELECT hf.is_demo INTO NEW.is_demo FROM public.help_forms hf WHERE hf.help_form_id = NEW.help_form_id;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_redaction_term_inherit_demo ON whistleblower_redaction_terms;
CREATE TRIGGER trg_redaction_term_inherit_demo
    BEFORE INSERT ON whistleblower_redaction_terms
    FOR EACH ROW EXECUTE FUNCTION accmis_redaction_term_inherit_demo();

ALTER TABLE whistleblower_redaction_terms ENABLE ROW LEVEL SECURITY;
ALTER TABLE whistleblower_redaction_terms FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS whistleblower_terms_scope ON whistleblower_redaction_terms;
CREATE POLICY whistleblower_terms_scope
    ON whistleblower_redaction_terms
    FOR ALL
    USING (
        accmis_current_role() IN ('COUNSEL', 'SUPERVISOR', 'PROSECUTOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN')
        OR (
            accmis_current_role() = 'ADVOCATE'
            AND EXISTS (
                SELECT 1 FROM complaints c
                WHERE c.help_form_id = whistleblower_redaction_terms.help_form_id
                  AND accmis_advocate_sees_complaint(c.complaint_id)
            )
        )
    )
    WITH CHECK (accmis_current_role() IN ('COUNSEL', 'SUPERVISOR'));

REVOKE ALL ON whistleblower_redaction_terms FROM accmis_app_user;
GRANT SELECT, INSERT ON whistleblower_redaction_terms TO accmis_app_user;

-- =============================================================================
-- 3. ADVOCATE REPLIES — APPEND-ONLY, ONE NEW VERSION PER SUBMISSION
--    version, submitted_at, is_late and is_demo are set by the database, not the caller.
--    Late replies are accepted and flagged against s53_response_deadline_at.
-- =============================================================================
CREATE TABLE IF NOT EXISTS advocate_replies (
    reply_id           UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id       UUID NOT NULL REFERENCES complaints(complaint_id),
    version            INT NOT NULL CHECK (version >= 1),
    advocate_sub       VARCHAR(160) NOT NULL CHECK (btrim(advocate_sub) <> ''),
    p105_roll_number   VARCHAR(32) NOT NULL CHECK (p105_roll_number ~ '^P\.105/\d{4,6}/\d{2}$'),
    reply_payload_json JSONB NOT NULL CHECK (jsonb_typeof(reply_payload_json) = 'object'),
    is_late            BOOLEAN NOT NULL DEFAULT FALSE,
    submitted_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    is_demo            BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (complaint_id, version)
);

CREATE INDEX IF NOT EXISTS idx_advocate_replies_roll ON advocate_replies (p105_roll_number, complaint_id);

CREATE OR REPLACE FUNCTION accmis_prepare_advocate_reply()
RETURNS TRIGGER
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    v_served_at  TIMESTAMPTZ;
    v_deadline   TIMESTAMPTZ;
    v_is_demo    BOOLEAN;
    v_roll       VARCHAR(32);
BEGIN
    -- Serialise versions per complaint.
    PERFORM pg_advisory_xact_lock(hashtextextended('advocate_replies:' || NEW.complaint_id::text, 0));

    SELECT c.s53_notice_served_at, c.s53_response_deadline_at, c.is_demo, a.p105_roll_number
      INTO v_served_at, v_deadline, v_is_demo, v_roll
    FROM public.complaints c
    LEFT JOIN public.advocates a ON a.advocate_id = c.primary_advocate_id
    WHERE c.complaint_id = NEW.complaint_id;

    IF NOT FOUND OR v_served_at IS NULL THEN
        RAISE EXCEPTION 'ERR_REPLY_NOT_SERVED: Section 53 service has not been recorded for this complaint'
            USING ERRCODE = 'check_violation';
    END IF;
    IF v_roll IS DISTINCT FROM NEW.p105_roll_number THEN
        RAISE EXCEPTION 'ERR_REPLY_ROLL_MISMATCH: reply roll number is not the complaint''s respondent'
            USING ERRCODE = 'check_violation';
    END IF;

    NEW.submitted_at := NOW();
    NEW.is_late := v_deadline IS NOT NULL AND NEW.submitted_at > v_deadline;
    NEW.is_demo := v_is_demo;
    SELECT COALESCE(MAX(r.version), 0) + 1 INTO NEW.version
    FROM public.advocate_replies r
    WHERE r.complaint_id = NEW.complaint_id;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_prepare_advocate_reply ON advocate_replies;
CREATE TRIGGER trg_prepare_advocate_reply
    BEFORE INSERT ON advocate_replies
    FOR EACH ROW EXECUTE FUNCTION accmis_prepare_advocate_reply();

CREATE OR REPLACE FUNCTION accmis_prevent_advocate_reply_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'ERR_IMMUTABLE_ADVOCATE_REPLY: % on % is not permitted; submit a new version',
        TG_OP, TG_TABLE_NAME
        USING ERRCODE = 'insufficient_privilege';
END;
$$;

DROP TRIGGER IF EXISTS trg_immutable_advocate_replies ON advocate_replies;
CREATE TRIGGER trg_immutable_advocate_replies
    BEFORE UPDATE OR DELETE ON advocate_replies
    FOR EACH ROW EXECUTE FUNCTION accmis_prevent_advocate_reply_mutation();

DROP TRIGGER IF EXISTS trg_immutable_advocate_replies_truncate ON advocate_replies;
CREATE TRIGGER trg_immutable_advocate_replies_truncate
    BEFORE TRUNCATE ON advocate_replies
    FOR EACH STATEMENT EXECUTE FUNCTION accmis_prevent_advocate_reply_mutation();

ALTER TABLE advocate_replies ENABLE ROW LEVEL SECURITY;
ALTER TABLE advocate_replies FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS advocate_replies_select ON advocate_replies;
CREATE POLICY advocate_replies_select
    ON advocate_replies
    FOR SELECT
    USING (
        accmis_current_role() IN ('COUNSEL', 'SUPERVISOR', 'PROSECUTOR', 'MEDIATOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN')
        OR (
            accmis_current_role() = 'ADVOCATE'
            AND p105_roll_number = accmis_current_p105()
            AND accmis_advocate_sees_complaint(complaint_id)
        )
    );

DROP POLICY IF EXISTS advocate_replies_insert ON advocate_replies;
CREATE POLICY advocate_replies_insert
    ON advocate_replies
    FOR INSERT
    WITH CHECK (
        accmis_current_role() = 'ADVOCATE'
        AND p105_roll_number = accmis_current_p105()
        AND advocate_sub = current_setting('app.actor_sub', true)
        AND accmis_advocate_sees_complaint(complaint_id)
    );

REVOKE ALL ON advocate_replies FROM accmis_app_user;
GRANT SELECT, INSERT ON advocate_replies TO accmis_app_user;

-- =============================================================================
-- 4. SAFE-HARBOUR PROPOSALS (R19)
--    One proposal per reply version. The schedule must sum exactly to total_kes and have
--    `months` entries; the allowed month range is a setting (SAFE_HARBOR_MONTHS_RANGE),
--    enforced by the API, so it is not hard-coded here. Status changes are not granted yet.
-- =============================================================================
CREATE TABLE IF NOT EXISTS safe_harbor_proposals (
    proposal_id      UUID PRIMARY KEY DEFAULT uuidv7(),
    reply_id         UUID NOT NULL UNIQUE REFERENCES advocate_replies(reply_id),
    complaint_id     UUID NOT NULL REFERENCES complaints(complaint_id),
    advocate_sub     VARCHAR(160) NOT NULL,
    p105_roll_number VARCHAR(32) NOT NULL CHECK (p105_roll_number ~ '^P\.105/\d{4,6}/\d{2}$'),
    total_kes        NUMERIC(15,2) NOT NULL CHECK (total_kes > 0),
    months           INT NOT NULL CHECK (months >= 1),
    schedule_json    JSONB NOT NULL CHECK (jsonb_typeof(schedule_json) = 'array'),
    status           VARCHAR(16) NOT NULL DEFAULT 'PROPOSED'
        CHECK (status IN ('PROPOSED', 'ACCEPTED', 'DECLINED', 'WITHDRAWN')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    is_demo          BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_safe_harbor_proposals_complaint ON safe_harbor_proposals (complaint_id, created_at DESC);

CREATE OR REPLACE FUNCTION accmis_prepare_safe_harbor_proposal()
RETURNS TRIGGER
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    v_reply public.advocate_replies%ROWTYPE;
    v_sum   NUMERIC;
    v_len   INT;
BEGIN
    SELECT * INTO v_reply FROM public.advocate_replies WHERE reply_id = NEW.reply_id;
    IF NOT FOUND
       OR v_reply.complaint_id <> NEW.complaint_id
       OR v_reply.p105_roll_number <> NEW.p105_roll_number
       OR v_reply.advocate_sub <> NEW.advocate_sub THEN
        RAISE EXCEPTION 'ERR_SAFE_HARBOR_REPLY_MISMATCH: proposal must belong to its reply'
            USING ERRCODE = 'check_violation';
    END IF;

    SELECT COALESCE(SUM(x::numeric(15,2)), 0), COUNT(*)
      INTO v_sum, v_len
    FROM jsonb_array_elements_text(NEW.schedule_json) AS x;
    IF v_len <> NEW.months OR v_sum <> NEW.total_kes THEN
        RAISE EXCEPTION 'ERR_SAFE_HARBOR_SCHEDULE_INVALID: schedule must have % entries summing to %',
            NEW.months, NEW.total_kes
            USING ERRCODE = 'check_violation';
    END IF;

    NEW.status := 'PROPOSED';
    NEW.created_at := NOW();
    NEW.is_demo := v_reply.is_demo;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_prepare_safe_harbor_proposal ON safe_harbor_proposals;
CREATE TRIGGER trg_prepare_safe_harbor_proposal
    BEFORE INSERT ON safe_harbor_proposals
    FOR EACH ROW EXECUTE FUNCTION accmis_prepare_safe_harbor_proposal();

ALTER TABLE safe_harbor_proposals ENABLE ROW LEVEL SECURITY;
ALTER TABLE safe_harbor_proposals FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS safe_harbor_proposals_select ON safe_harbor_proposals;
CREATE POLICY safe_harbor_proposals_select
    ON safe_harbor_proposals
    FOR SELECT
    USING (
        accmis_current_role() IN ('COUNSEL', 'SUPERVISOR', 'PROSECUTOR', 'MEDIATOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN')
        OR (
            accmis_current_role() = 'ADVOCATE'
            AND p105_roll_number = accmis_current_p105()
            AND accmis_advocate_sees_complaint(complaint_id)
        )
    );

DROP POLICY IF EXISTS safe_harbor_proposals_insert ON safe_harbor_proposals;
CREATE POLICY safe_harbor_proposals_insert
    ON safe_harbor_proposals
    FOR INSERT
    WITH CHECK (
        accmis_current_role() = 'ADVOCATE'
        AND p105_roll_number = accmis_current_p105()
        AND advocate_sub = current_setting('app.actor_sub', true)
        AND accmis_advocate_sees_complaint(complaint_id)
    );

REVOKE ALL ON safe_harbor_proposals FROM accmis_app_user;
GRANT SELECT, INSERT ON safe_harbor_proposals TO accmis_app_user;

COMMIT;
