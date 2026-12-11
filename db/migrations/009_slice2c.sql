-- ACCMIS SLICE 2C HARDENING — DEMO SERIAL NAMESPACE, SCORECARD DEMO ISOLATION, NO-CYCLE REF SEQ
-- Idempotent: safe to run on an empty database and re-run on the same database.
-- Schema only; zero demo rows.

BEGIN;

-- =============================================================================
-- 1. DEMO CERTIFICATE SERIAL NAMESPACE (bidirectional CHECK)
--    Real serials keep ^COGS-\d{4}-\d{5}$ (never COGS-DEMO-*);
--    Demo rows must use ^COGS-DEMO-[A-Z0-9-]+$ and COGS-DEMO-* requires is_demo = TRUE.
-- =============================================================================
ALTER TABLE cogs_requests
    DROP CONSTRAINT IF EXISTS cogs_requests_certificate_serial_check;

ALTER TABLE cogs_requests
    ADD CONSTRAINT cogs_requests_certificate_serial_check CHECK (
        certificate_serial IS NULL
        OR (is_demo AND certificate_serial ~ '^COGS-DEMO-[A-Z0-9-]+$')
        OR (NOT is_demo AND certificate_serial ~ '^COGS-\d{4}-\d{5}$')
    );

-- =============================================================================
-- 2. REFERENCE NUMBER SEQUENCE: NO CYCLE (fail closed instead of repeating)
-- =============================================================================
ALTER SEQUENCE acc_ref_number_seq NO CYCLE;

-- =============================================================================
-- 3. SCORECARD DEMO ISOLATION (production excludes is_demo; demo views include)
-- =============================================================================
DROP VIEW IF EXISTS v_oag_lcms_court_stats_export;
DROP MATERIALIZED VIEW IF EXISTS mv_quarterly_acc_scorecard;
DROP MATERIALIZED VIEW IF EXISTS mv_quarterly_acc_scorecard_demo;

-- Production materialized view: excludes all is_demo = TRUE rows.
CREATE MATERIALIZED VIEW mv_quarterly_acc_scorecard AS
WITH
complaint_stats AS (
    SELECT
        COUNT(*) FILTER (
            WHERE NOT is_demo
              AND current_state NOT IN (
                'CLOSED_NO_PRIMA_FACIE', 'CLOSED_RECONCILED',
                'DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
        ) AS active_running_files,
        COUNT(*) FILTER (
            WHERE NOT is_demo
              AND current_state NOT IN ('STAGED', 'LEGACY_STAGED')
        ) AS total_registered_complaints,
        COUNT(*) FILTER (
            WHERE NOT is_demo
              AND (
                current_state IN ('IHADR_ACTIVE', 'CLOSED_RECONCILED')
                OR complaint_id IN (SELECT DISTINCT complaint_id FROM ihadr_mediation_notes WHERE NOT is_demo)
              )
        ) AS ihadr_referred_count,
        COUNT(*) FILTER (
            WHERE NOT is_demo AND current_state = 'CLOSED_RECONCILED'
        ) AS ihadr_settled_count,
        COUNT(*) FILTER (
            WHERE NOT is_demo
              AND current_state IN (
                'TRIBUNAL_PROSECUTION', 'DT_SETTLED', 'DT_CONVICTED',
                'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
              AND complaint_id IN (
                SELECT DISTINCT complaint_id FROM ihadr_mediation_notes
                WHERE NOT is_demo AND session_outcome = 'IMPASSE'
            )
        ) AS ihadr_escalated_count,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'TRIBUNAL_PROSECUTION') AS dt_filings_count,
        COUNT(*) FILTER (
            WHERE NOT is_demo AND current_state IN ('DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED')
        ) AS dt_total_dispositions,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'DT_SETTLED') AS dt_disposed_settled,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'DT_CONVICTED') AS dt_disposed_convicted,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'DT_WITHDRAWN') AS dt_disposed_withdrawn,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'DT_ABATED') AS dt_disposed_abated,
        COUNT(*) FILTER (WHERE NOT is_demo AND current_state = 'DT_ACQUITTED') AS dt_disposed_acquitted,
        ROUND(AVG(complainant_csat_score) FILTER (WHERE NOT is_demo)::NUMERIC, 2)::NUMERIC(5,2) AS avg_citizen_csat_score
    FROM complaints
),
walkin_stats AS (
    SELECT
        COUNT(*) FILTER (
            WHERE NOT is_demo
              AND intake_channel = 'WALK_IN'
              AND submitted_by_sub IS NOT NULL
        ) AS walkin_counter_logs,
        COUNT(*) FILTER (WHERE NOT is_demo) AS total_help_forms_received
    FROM help_forms
),
cogs_stats AS (
    SELECT
        COUNT(*) FILTER (WHERE NOT is_demo) AS cogs_requests_received,
        COUNT(*) FILTER (WHERE NOT is_demo AND status = 'APPROVED') AS cogs_approved_count,
        COUNT(*) FILTER (WHERE NOT is_demo AND status = 'DENIED') AS cogs_denied_count,
        COALESCE(SUM(application_fee_kes) FILTER (WHERE NOT is_demo AND ifmis_reconciled_at IS NOT NULL), 0.00)::NUMERIC(15,2) AS ifmis_reconciled_revenue_kes
    FROM cogs_requests
),
recovery_stats AS (
    SELECT
        COALESCE(
            SUM(kes_equivalent) FILTER (
                WHERE NOT is_demo
                  AND entry_type = 'INSTALLMENT_VERIFIED'
                  AND complainant_confirmed_at IS NOT NULL
            ),
            0.00
        )::NUMERIC(15,2) AS total_recovered_kes
    FROM recovery_ledger_entries
),
sanction_stats AS (
    SELECT
        COUNT(*) FILTER (WHERE NOT is_demo AND sanction_type = 'SUSPENSION') AS active_suspensions_count,
        COUNT(*) FILTER (WHERE NOT is_demo AND sanction_type = 'STRIKE_OFF') AS active_strikeoffs_count
    FROM advocate_sanctions
    WHERE sanction_type IN ('SUSPENSION', 'STRIKE_OFF')
      AND hc_stay_order_ref IS NULL
      AND reinstatement_order_ref IS NULL
      AND effective_from <= CURRENT_DATE
      AND (effective_until IS NULL OR effective_until >= CURRENT_DATE)
),
outreach_stats AS (
    SELECT
        COUNT(*) FILTER (WHERE NOT is_demo) AS outreach_events_count,
        COALESCE(SUM(attendee_count) FILTER (WHERE NOT is_demo), 0)::BIGINT AS outreach_students_reached
    FROM outreach_events
)
SELECT
    1 AS singleton_id,
    NOW()::TIMESTAMPTZ AS computed_at,
    FALSE AS includes_demo_data,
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

-- Demo-inclusive materialized view (used only when DEMO_MODE=true and ENV != production).
CREATE MATERIALIZED VIEW mv_quarterly_acc_scorecard_demo AS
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
        COUNT(*) FILTER (WHERE current_state = 'CLOSED_RECONCILED') AS ihadr_settled_count,
        COUNT(*) FILTER (
            WHERE current_state IN (
                'TRIBUNAL_PROSECUTION', 'DT_SETTLED', 'DT_CONVICTED',
                'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
            AND complaint_id IN (
                SELECT DISTINCT complaint_id FROM ihadr_mediation_notes WHERE session_outcome = 'IMPASSE'
            )
        ) AS ihadr_escalated_count,
        COUNT(*) FILTER (WHERE current_state = 'TRIBUNAL_PROSECUTION') AS dt_filings_count,
        COUNT(*) FILTER (
            WHERE current_state IN ('DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED')
        ) AS dt_total_dispositions,
        COUNT(*) FILTER (WHERE current_state = 'DT_SETTLED') AS dt_disposed_settled,
        COUNT(*) FILTER (WHERE current_state = 'DT_CONVICTED') AS dt_disposed_convicted,
        COUNT(*) FILTER (WHERE current_state = 'DT_WITHDRAWN') AS dt_disposed_withdrawn,
        COUNT(*) FILTER (WHERE current_state = 'DT_ABATED') AS dt_disposed_abated,
        COUNT(*) FILTER (WHERE current_state = 'DT_ACQUITTED') AS dt_disposed_acquitted,
        ROUND(AVG(complainant_csat_score)::NUMERIC, 2)::NUMERIC(5,2) AS avg_citizen_csat_score,
        BOOL_OR(is_demo) AS has_demo_complaints
    FROM complaints
),
walkin_stats AS (
    SELECT
        COUNT(*) FILTER (
            WHERE intake_channel = 'WALK_IN'
              AND submitted_by_sub IS NOT NULL
        ) AS walkin_counter_logs,
        COUNT(*) AS total_help_forms_received,
        BOOL_OR(is_demo) AS has_demo_help_forms
    FROM help_forms
),
cogs_stats AS (
    SELECT
        COUNT(*) AS cogs_requests_received,
        COUNT(*) FILTER (WHERE status = 'APPROVED') AS cogs_approved_count,
        COUNT(*) FILTER (WHERE status = 'DENIED') AS cogs_denied_count,
        COALESCE(SUM(application_fee_kes) FILTER (WHERE ifmis_reconciled_at IS NOT NULL), 0.00)::NUMERIC(15,2) AS ifmis_reconciled_revenue_kes,
        BOOL_OR(is_demo) AS has_demo_cogs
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
        COALESCE(SUM(attendee_count), 0)::BIGINT AS outreach_students_reached,
        BOOL_OR(is_demo) AS has_demo_outreach
    FROM outreach_events
)
SELECT
    1 AS singleton_id,
    NOW()::TIMESTAMPTZ AS computed_at,
    (COALESCE(cs.has_demo_complaints, FALSE) OR COALESCE(ws.has_demo_help_forms, FALSE) OR COALESCE(cg.has_demo_cogs, FALSE) OR COALESCE(os.has_demo_outreach, FALSE)) AS includes_demo_data,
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

CREATE UNIQUE INDEX idx_mv_quarterly_acc_scorecard_demo_singleton
    ON mv_quarterly_acc_scorecard_demo (singleton_id);

-- Production county & SOPPEC breakdown views exclude is_demo = TRUE.
CREATE OR REPLACE VIEW v_soppec_category_breakdown AS
WITH total_counts AS (
    SELECT GREATEST(COUNT(*), 1) AS grand_total FROM complaint_allegations WHERE NOT is_demo
)
SELECT
    ca.soppec_code,
    COUNT(ca.allegation_id) AS allegation_count,
    COUNT(DISTINCT ca.complaint_id) AS distinct_complaints_affected,
    ROUND((COUNT(ca.allegation_id)::NUMERIC / tc.grand_total::NUMERIC) * 100, 1) AS share_percentage,
    COALESCE(SUM(ca.claimed_amount), 0.00)::NUMERIC(15,2) AS total_claimed_kes
FROM complaint_allegations ca
CROSS JOIN total_counts tc
WHERE NOT ca.is_demo
GROUP BY ca.soppec_code, tc.grand_total
ORDER BY allegation_count DESC;

CREATE OR REPLACE VIEW v_county_raw_distribution AS
SELECT
    kc.county_code,
    kc.county_name,
    kc.office_region_id,
    COUNT(DISTINCT c.complaint_id) AS raw_complaint_count,
    COALESCE(SUM(rle.kes_equivalent) FILTER (
        WHERE rle.entry_type = 'INSTALLMENT_VERIFIED' AND rle.complainant_confirmed_at IS NOT NULL
    ), 0.00)::NUMERIC(15,2) AS raw_recovered_kes
FROM kenya_counties kc
LEFT JOIN complaints c ON kc.county_code = c.county_code AND NOT c.is_demo
LEFT JOIN recovery_ledger_entries rle ON c.complaint_id = rle.complaint_id AND NOT rle.is_demo
GROUP BY kc.county_code, kc.county_name, kc.office_region_id
ORDER BY kc.county_code ASC;

-- Demo-inclusive breakdown views.
CREATE OR REPLACE VIEW v_soppec_category_breakdown_demo AS
WITH total_counts AS (
    SELECT GREATEST(COUNT(*), 1) AS grand_total FROM complaint_allegations
)
SELECT
    ca.soppec_code,
    COUNT(ca.allegation_id) AS allegation_count,
    COUNT(DISTINCT ca.complaint_id) AS distinct_complaints_affected,
    ROUND((COUNT(ca.allegation_id)::NUMERIC / tc.grand_total::NUMERIC) * 100, 1) AS share_percentage,
    COALESCE(SUM(ca.claimed_amount), 0.00)::NUMERIC(15,2) AS total_claimed_kes
FROM complaint_allegations ca
CROSS JOIN total_counts tc
GROUP BY ca.soppec_code, tc.grand_total
ORDER BY allegation_count DESC;

CREATE OR REPLACE VIEW v_county_raw_distribution_demo AS
SELECT
    kc.county_code,
    kc.county_name,
    kc.office_region_id,
    COUNT(DISTINCT c.complaint_id) AS raw_complaint_count,
    COALESCE(SUM(rle.kes_equivalent) FILTER (
        WHERE rle.entry_type = 'INSTALLMENT_VERIFIED' AND rle.complainant_confirmed_at IS NOT NULL
    ), 0.00)::NUMERIC(15,2) AS raw_recovered_kes
FROM kenya_counties kc
LEFT JOIN complaints c ON kc.county_code = c.county_code
LEFT JOIN recovery_ledger_entries rle ON c.complaint_id = rle.complaint_id
GROUP BY kc.county_code, kc.county_name, kc.office_region_id
ORDER BY kc.county_code ASC;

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

CREATE OR REPLACE FUNCTION accmis_refresh_quarterly_scorecard()
RETURNS VOID
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
BEGIN
    REFRESH MATERIALIZED VIEW CONCURRENTLY public.mv_quarterly_acc_scorecard;
    REFRESH MATERIALIZED VIEW CONCURRENTLY public.mv_quarterly_acc_scorecard_demo;
END;
$$;

REVOKE ALL ON FUNCTION accmis_refresh_quarterly_scorecard() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION accmis_refresh_quarterly_scorecard() TO accmis_app_user;

GRANT SELECT ON
    mv_quarterly_acc_scorecard,
    mv_quarterly_acc_scorecard_demo,
    v_soppec_category_breakdown,
    v_soppec_category_breakdown_demo,
    v_county_raw_distribution,
    v_county_raw_distribution_demo,
    v_oag_lcms_court_stats_export
TO accmis_app_user;

COMMIT;
