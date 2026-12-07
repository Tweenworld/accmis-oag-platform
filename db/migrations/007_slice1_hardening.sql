-- ACCMIS SLICE 1 HARDENING & PUBLIC TRACKER — POSTGRESQL 18.x
-- Idempotent: safe to run on an empty database and re-run on the same database.
-- No demo rows here; demo data stays in db/seeds/demo/.

BEGIN;

-- =============================================================================
-- TASK A: INTAKE CHANNEL & VERIFIED ATTRIBUTION
-- =============================================================================
ALTER TABLE help_forms
    ADD COLUMN IF NOT EXISTS submitted_by_sub VARCHAR(160),
    ADD COLUMN IF NOT EXISTS captured_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS captured_by_claimed VARCHAR(160);

ALTER TABLE help_forms
    DROP CONSTRAINT IF EXISTS help_forms_intake_channel_check;

ALTER TABLE help_forms
    ADD CONSTRAINT help_forms_intake_channel_check CHECK (intake_channel IN (
        'PUBLIC_WEB', 'ECITIZEN', 'WALK_IN', 'VOICE_KIOSK', 'EMAIL', 'USSD', 'SUA_SPONTE'
    ));

-- Recreate the quarterly scorecard materialized view so walkin_counter_logs counts
-- ONLY WALK_IN rows with a non-null verified submitted_by_sub.
DROP VIEW IF EXISTS v_oag_lcms_court_stats_export;
DROP MATERIALIZED VIEW IF EXISTS mv_quarterly_acc_scorecard;

CREATE MATERIALIZED VIEW mv_quarterly_acc_scorecard AS
WITH
complaint_stats AS (
    SELECT
        COUNT(*) FILTER (
            WHERE current_state NOT IN (
                'CLOSED_NO_PRIMA_FACIE', 'CLOSED_RECONCILED',
                'DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
        ) AS active_running_files,
        COUNT(*) FILTER (
            WHERE current_state NOT IN ('STAGED', 'LEGACY_STAGED')
        ) AS total_registered_complaints,
        COUNT(*) FILTER (
            WHERE current_state IN ('IHADR_ACTIVE', 'CLOSED_RECONCILED')
               OR complaint_id IN (SELECT DISTINCT complaint_id FROM ihadr_mediation_notes)
        ) AS ihadr_referred_count,
        COUNT(*) FILTER (
            WHERE current_state = 'CLOSED_RECONCILED'
        ) AS ihadr_settled_count,
        COUNT(*) FILTER (
            WHERE current_state IN (
                'TRIBUNAL_PROSECUTION', 'DT_SETTLED', 'DT_CONVICTED',
                'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
            AND complaint_id IN (
                SELECT DISTINCT complaint_id FROM ihadr_mediation_notes WHERE session_outcome = 'IMPASSE'
            )
        ) AS ihadr_escalated_count,
        COUNT(*) FILTER (
            WHERE current_state = 'TRIBUNAL_PROSECUTION'
        ) AS dt_filings_count,
        COUNT(*) FILTER (
            WHERE current_state IN ('DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED')
        ) AS dt_total_dispositions,
        COUNT(*) FILTER (WHERE current_state = 'DT_SETTLED') AS dt_disposed_settled,
        COUNT(*) FILTER (WHERE current_state = 'DT_CONVICTED') AS dt_disposed_convicted,
        COUNT(*) FILTER (WHERE current_state = 'DT_WITHDRAWN') AS dt_disposed_withdrawn,
        COUNT(*) FILTER (WHERE current_state = 'DT_ABATED') AS dt_disposed_abated,
        COUNT(*) FILTER (WHERE current_state = 'DT_ACQUITTED') AS dt_disposed_acquitted,
        ROUND(AVG(complainant_csat_score)::NUMERIC, 2)::NUMERIC(5,2) AS avg_citizen_csat_score
    FROM complaints
),
walkin_stats AS (
    SELECT
        COUNT(*) FILTER (
            WHERE intake_channel = 'WALK_IN'
              AND submitted_by_sub IS NOT NULL
        ) AS walkin_counter_logs,
        COUNT(*) AS total_help_forms_received
    FROM help_forms
),
cogs_stats AS (
    SELECT
        COUNT(*) AS cogs_requests_received,
        COUNT(*) FILTER (WHERE status = 'APPROVED') AS cogs_approved_count,
        COUNT(*) FILTER (WHERE status = 'DENIED') AS cogs_denied_count,
        COALESCE(SUM(application_fee_kes) FILTER (WHERE ifmis_reconciled_at IS NOT NULL), 0.00)::NUMERIC(15,2) AS ifmis_reconciled_revenue_kes
    FROM cogs_requests
),
recovery_stats AS (
    SELECT
        COALESCE(
            SUM(kes_equivalent) FILTER (
                WHERE entry_type = 'INSTALLMENT_VERIFIED'
                  AND complainant_confirmed_at IS NOT NULL
            ),
            0.00
        )::NUMERIC(15,2) AS total_recovered_kes
    FROM recovery_ledger_entries
),
sanction_stats AS (
    SELECT
        COUNT(*) FILTER (WHERE sanction_type = 'SUSPENSION') AS active_suspensions_count,
        COUNT(*) FILTER (WHERE sanction_type = 'STRIKE_OFF') AS active_strikeoffs_count
    FROM v_active_advocate_sanctions
),
outreach_stats AS (
    SELECT
        COUNT(*) AS outreach_events_count,
        COALESCE(SUM(attendee_count), 0)::BIGINT AS outreach_students_reached
    FROM outreach_events
)
SELECT
    1 AS singleton_id,
    NOW()::TIMESTAMPTZ AS computed_at,
    cs.active_running_files,
    ws.walkin_counter_logs,
    ws.total_help_forms_received,
    cs.total_registered_complaints,
    cg.cogs_requests_received,
    cg.cogs_approved_count,
    cg.cogs_denied_count,
    cg.ifmis_reconciled_revenue_kes,
    cs.ihadr_referred_count,
    cs.ihadr_settled_count,
    cs.ihadr_escalated_count,
    rs.total_recovered_kes,
    cs.dt_filings_count,
    cs.dt_total_dispositions,
    cs.dt_disposed_settled,
    cs.dt_disposed_convicted,
    cs.dt_disposed_withdrawn,
    cs.dt_disposed_abated,
    cs.dt_disposed_acquitted,
    ss.active_suspensions_count,
    ss.active_strikeoffs_count,
    os.outreach_events_count,
    os.outreach_students_reached,
    cs.avg_citizen_csat_score
FROM complaint_stats cs
CROSS JOIN walkin_stats ws
CROSS JOIN cogs_stats cg
CROSS JOIN recovery_stats rs
CROSS JOIN sanction_stats ss
CROSS JOIN outreach_stats os;

CREATE UNIQUE INDEX idx_mv_quarterly_acc_scorecard_singleton
    ON mv_quarterly_acc_scorecard (singleton_id);

CREATE OR REPLACE VIEW v_oag_lcms_court_stats_export AS
SELECT
    computed_at::TIMESTAMPTZ AS snapshot_timestamp,
    dt_filings_count AS tribunal_filings_total,
    dt_total_dispositions AS tribunal_dispositions_total,
    dt_disposed_settled AS dispositions_settled,
    dt_disposed_convicted AS dispositions_convicted,
    dt_disposed_withdrawn AS dispositions_withdrawn,
    dt_disposed_abated AS dispositions_abated,
    dt_disposed_acquitted AS dispositions_acquitted,
    active_suspensions_count AS enforced_suspensions_total,
    active_strikeoffs_count AS enforced_strikeoffs_total
FROM mv_quarterly_acc_scorecard;

GRANT SELECT ON mv_quarterly_acc_scorecard TO accmis_app_user;
GRANT SELECT ON v_oag_lcms_court_stats_export TO accmis_app_user;

-- =============================================================================
-- TASK B: RECORD SERVICE OF NOTICE (SECTION 53 CLOCK) + IMMUTABILITY
-- =============================================================================
ALTER TABLE complaints
    ADD COLUMN IF NOT EXISTS s53_service_method VARCHAR(32)
        CHECK (s53_service_method IS NULL OR s53_service_method IN ('EMAIL', 'REGISTERED_POST', 'PERSONAL_SERVICE')),
    ADD COLUMN IF NOT EXISTS s53_service_proof_ref VARCHAR(256),
    ADD COLUMN IF NOT EXISTS s53_service_recorded_by VARCHAR(160),
    ADD COLUMN IF NOT EXISTS s53_service_recorded_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS s53_response_days INT
        CHECK (s53_response_days IS NULL OR s53_response_days > 0),
    ADD COLUMN IF NOT EXISTS tracking_key_version SMALLINT NOT NULL DEFAULT 1;

CREATE OR REPLACE FUNCTION accmis_section53_deadline(served_at TIMESTAMPTZ, response_days INT)
RETURNS TIMESTAMPTZ
LANGUAGE sql
IMMUTABLE
AS $$
    SELECT served_at + (COALESCE(response_days, 14) * INTERVAL '24 hours');
$$;

CREATE OR REPLACE FUNCTION accmis_set_section53_deadline()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.s53_notice_served_at IS NULL THEN
        NEW.s53_response_deadline_at := NULL;
    ELSE
        NEW.s53_response_deadline_at := accmis_section53_deadline(
            NEW.s53_notice_served_at,
            NEW.s53_response_days
        );
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_set_section53_deadline ON complaints;
CREATE TRIGGER trg_set_section53_deadline
    BEFORE INSERT OR UPDATE OF s53_notice_served_at, s53_response_days, s53_response_deadline_at ON complaints
    FOR EACH ROW EXECUTE FUNCTION accmis_set_section53_deadline();

CREATE OR REPLACE FUNCTION accmis_protect_s53_service_fields()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF OLD.s53_notice_served_at IS NOT NULL THEN
        IF (
            NEW.s53_notice_served_at IS DISTINCT FROM OLD.s53_notice_served_at
            OR NEW.s53_service_method IS DISTINCT FROM OLD.s53_service_method
            OR NEW.s53_service_proof_ref IS DISTINCT FROM OLD.s53_service_proof_ref
            OR NEW.s53_service_recorded_by IS DISTINCT FROM OLD.s53_service_recorded_by
            OR NEW.s53_service_recorded_at IS DISTINCT FROM OLD.s53_service_recorded_at
            OR NEW.s53_response_days IS DISTINCT FROM OLD.s53_response_days
        ) THEN
            IF current_setting('app.s53_service_correction', true) IS DISTINCT FROM 'true' THEN
                RAISE EXCEPTION 'ERR_S53_SERVICE_IMMUTABLE: recorded Section 53 service fields cannot be modified directly'
                    USING ERRCODE = '42501';
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_protect_s53_service_fields ON complaints;
CREATE TRIGGER trg_protect_s53_service_fields
    BEFORE UPDATE ON complaints
    FOR EACH ROW EXECUTE FUNCTION accmis_protect_s53_service_fields();

-- Align acc_ref_number_seq past any seeded ACC/YYYY/NNNNN rows so intake never collides.
SELECT setval(
    'acc_ref_number_seq',
    GREATEST(
        1,
        COALESCE(
            (
                SELECT MAX(NULLIF(regexp_replace(acc_ref_number, '^ACC/\d{4}/', ''), '')::INT)
                FROM complaints
                WHERE acc_ref_number ~ '^ACC/\d{4}/\d{5}$'
            ),
            0
        )
    ),
    TRUE
);

COMMIT;
