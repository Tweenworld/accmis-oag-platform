
-- ACCMIS ANALYTICS & ZERO-PII REPORTING VIEWS — POSTGRESQL 18.7

BEGIN;

-- 1. MASTER QUARTERLY ACC SCORECARD MATERIALIZED VIEW 
-- Uses unique index to support non-blocking REFRESH MATERIALIZED VIEW CONCURRENTLY
CREATE MATERIALIZED VIEW mv_quarterly_acc_scorecard AS
WITH
complaint_stats AS (
    SELECT
        -- KPI 1: Active Running Files (excluding closed/disposed states)
        COUNT(*) FILTER (
            WHERE current_state NOT IN (
                'CLOSED_NO_PRIMA_FACIE', 'CLOSED_RECONCILED',
                'DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
            )
        ) AS active_running_files,

        -- KPI 3: Registered Statutory Complaints (distinct files, excluding STAGED/LEGACY_STAGED)
        COUNT(*) FILTER (
            WHERE current_state NOT IN ('STAGED', 'LEGACY_STAGED')
        ) AS total_registered_complaints,

        -- KPI 6: IHADR Referrals & Outcomes (79 referred: 21 settled, 58 escalated)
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

        -- KPI 8 & 9: Disciplinary Tribunal Filings (47 active) & Dispositions (49 breakdown)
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

        -- Goodhart's Law Quality Counter-Balance (R31)
        ROUND(AVG(complainant_csat_score)::NUMERIC, 2)::NUMERIC(5,2) AS avg_citizen_csat_score
    FROM complaints
),
walkin_stats AS (
    SELECT
        -- KPI 2: Walk-In Counter Logs tracked separately from registered complaints
        COUNT(*) FILTER (WHERE intake_channel = 'WALK_IN') AS walkin_counter_logs,
        COUNT(*) AS total_help_forms_received
    FROM help_forms
),
cogs_stats AS (
    SELECT
        -- KPI 4 & 5: Certificates of Good Standing (105 received, 97 approved, 8 denied)
        COUNT(*) AS cogs_requests_received,
        COUNT(*) FILTER (WHERE status = 'APPROVED') AS cogs_approved_count,
        COUNT(*) FILTER (WHERE status = 'DENIED') AS cogs_denied_count,
        -- IFMIS Statutory Fee Revenue (R33 — strictly separated from client restitution)
        COALESCE(SUM(application_fee_kes) FILTER (WHERE ifmis_reconciled_at IS NOT NULL), 0.00)::NUMERIC(15,2) AS ifmis_reconciled_revenue_kes
    FROM cogs_requests
),
recovery_stats AS (
    SELECT
        -- KPI 7: Exact cent-precision client recoveries (KES 24,794,270.00 baseline)
        -- Counts ONLY bilaterally confirmed direct installments (excludes unconfirmed & court offsets)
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
        -- KPI 10 & 11: Enforced Advocate Suspensions (3) & Strike-Offs (1)
        COUNT(*) FILTER (WHERE sanction_type = 'SUSPENSION') AS active_suspensions_count,
        COUNT(*) FILTER (WHERE sanction_type = 'STRIKE_OFF') AS active_strikeoffs_count
    FROM v_active_advocate_sanctions
),
outreach_stats AS (
    SELECT
        -- KPI 12, 13 & 14: KSL / Law School Outreach Lectures (2 events, 1,330 students)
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

-- 2. ALL 13 SOPPEC VIOLATION CATEGORY DISTRIBUTION VIEW 
-- Counts allegations independently from distinct statutory files so compound charges never inflate caseloads
CREATE OR REPLACE VIEW v_soppec_category_breakdown AS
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

-- 3. RAW 47-COUNTY & REGIONAL BREAKDOWN VIEW (FED INTO RUST K-ANONYMITY k>=5 SCRUBBER) 
-- Note: Direct external exposure MUST pass through Rust privacy_scrubber.rs to suppress cells < 5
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
LEFT JOIN complaints c ON kc.county_code = c.county_code
LEFT JOIN recovery_ledger_entries rle ON c.complaint_id = rle.complaint_id
GROUP BY kc.county_code, kc.county_name, kc.office_region_id
ORDER BY kc.county_code ASC;

-- 4. ZERO-PII OAG LCMS COURT-CASE STATISTICS PROJECTION 
-- Strictly court/tribunal volume & disposition metrics only — zero advocate/citizen PII or ACC/ refs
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

-- 5. GRANT READ PERMISSIONS TO NON-SUPERUSER APPLICATION ROLE
GRANT SELECT ON mv_quarterly_acc_scorecard TO accmis_app_user;
GRANT SELECT ON v_soppec_category_breakdown TO accmis_app_user;
GRANT SELECT ON v_county_raw_distribution TO accmis_app_user;
GRANT SELECT ON v_oag_lcms_court_stats_export TO accmis_app_user;

COMMIT;
