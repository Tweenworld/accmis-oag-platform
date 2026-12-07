-- ACCMIS TYPE-SAFE SQLC QUERIES — CORE INTAKE, TRIAGE, WORKBENCH & SCORECARD
-- Compiled by sqlc v1.31.1 against PostgreSQL 18.7 (001_init_schema.sql)

-- name: CreateHelpForm :one
INSERT INTO help_forms (
    intake_channel,
    office_region_id,
    county_code,
    huduma_centre_code,
    complainant_id_hash,
    complainant_pii_enc,
    is_whistleblower_protected,
    whistleblower_token,
    is_pauperis_waiver_approved,
    is_vexatious_flagged,
    crisis_flag,
    narrative_text,
    narrative_language,
    narrative_embedding,
    citizen_readback_confirmed_at,
    complainant_pepper_key_version,
    is_demo
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
    sqlc.arg(complainant_pepper_key_version)::smallint,
    sqlc.arg(is_demo)::boolean
)
RETURNING *;

-- name: GetHelpFormByID :one
SELECT * FROM help_forms
WHERE help_form_id = $1;

-- name: CountRecentHelpFormsByIdentity :one
SELECT COUNT(*) FROM help_forms
WHERE complainant_id_hash = $1
  AND created_at >= NOW() - INTERVAL '24 hours';

-- name: FindHybridDuplicateComplaints :many
-- Detects potential duplicate or mass-victim syndicate filings via exact identity hash
-- or BGE-M3 pgvector cosine similarity > 0.82 within a rolling window 
SELECT
    c.complaint_id,
    c.acc_ref_number,
    c.current_state,
    c.master_docket_id,
    c.cluster_type,
    COALESCE((1 - (hf.narrative_embedding <=> sqlc.narg('narrative_embedding')::vector))::float8, 0.0) AS semantic_similarity
FROM complaints c
JOIN help_forms hf ON c.help_form_id = hf.help_form_id
LEFT JOIN advocates a ON c.primary_advocate_id = a.advocate_id
WHERE c.created_at >= NOW() - INTERVAL '30 days'
  AND (
      (
          hf.complainant_id_hash = sqlc.arg('complainant_id_hash')::varchar(64)
          AND c.primary_advocate_id = sqlc.narg('advocate_id')
      )
      OR (
          (c.primary_advocate_id = sqlc.narg('advocate_id') OR a.law_firm_reg_no = sqlc.narg('law_firm_reg_no'))
          AND hf.narrative_embedding IS NOT NULL
          AND sqlc.narg('narrative_embedding')::vector IS NOT NULL
          AND (1 - (hf.narrative_embedding <=> sqlc.narg('narrative_embedding')::vector)) > 0.82
      )
  )
ORDER BY semantic_similarity DESC;

-- name: SearchAdvocatesFuzzy :many
-- Bilingual trigram fuzzy search across name, law firm, town & building
-- Pair with SET LOCAL pg_trgm.word_similarity_threshold = 0.30 in the calling transaction.
SELECT
    advocate_id,
    p105_roll_number,
    full_name,
    law_firm_reg_no,
    law_firm_name,
    office_town,
    office_building,
    county_code,
    lsk_practising_status,
    is_vip_public_figure,
    word_similarity(
        $1::text,
        full_name || ' ' || COALESCE(law_firm_name, '') || ' ' || COALESCE(office_town, '') || ' ' || COALESCE(office_building, '')
    )::float8 AS match_score
FROM advocates
WHERE $1::text <% (full_name || ' ' || COALESCE(law_firm_name, '') || ' ' || COALESCE(office_town, '') || ' ' || COALESCE(office_building, ''))
ORDER BY match_score DESC, full_name ASC
LIMIT 15;

-- name: SearchAdvocatesFuzzyWithTrigram :many
-- Bilingual trigram fuzzy search with local threshold setting (0.30).
-- SET LOCAL is transaction-scoped and automatically rolled back.
SELECT
    advocate_id,
    p105_roll_number,
    full_name,
    law_firm_reg_no,
    law_firm_name,
    office_town,
    office_building,
    county_code,
    lsk_practising_status,
    is_vip_public_figure,
    word_similarity(
        $1::text,
        full_name || ' ' || COALESCE(law_firm_name, '') || ' ' || COALESCE(office_town, '') || ' ' || COALESCE(office_building, '')
    )::float8 AS match_score
FROM advocates
WHERE $1::text <% (full_name || ' ' || COALESCE(law_firm_name, '') || ' ' || COALESCE(office_town, '') || ' ' || COALESCE(office_building, ''))
ORDER BY match_score DESC, full_name ASC
LIMIT 15;

-- name: RegisterComplaintFromHelpForm :one
INSERT INTO complaints (
    acc_ref_number,
    help_form_id,
    primary_advocate_id,
    assigned_counsel_id,
    office_region_id,
    county_code,
    current_state,
    security_tier,
    ethical_wall_panel_subs,
    incident_date,
    incident_age_years,
    fraud_concealment_pleaded,
    is_limitation_flagged,
    is_high_distress_case,
    parallel_police_ob,
    parallel_civil_suit,
    legacy_qr_barcode,
    is_demo
) VALUES (
    sqlc.arg(acc_ref_number),
    sqlc.arg(help_form_id),
    sqlc.arg(primary_advocate_id),
    sqlc.arg(assigned_counsel_id),
    sqlc.arg(office_region_id),
    sqlc.arg(county_code),
    sqlc.arg(current_state),
    sqlc.arg(security_tier),
    sqlc.arg(ethical_wall_panel_subs),
    COALESCE(sqlc.narg(incident_date)::date, CURRENT_DATE),
    sqlc.arg(incident_age_years),
    sqlc.arg(fraud_concealment_pleaded),
    sqlc.arg(is_limitation_flagged),
    sqlc.arg(is_high_distress_case),
    sqlc.narg(parallel_police_ob),
    sqlc.narg(parallel_civil_suit),
    sqlc.narg(legacy_qr_barcode),
    sqlc.arg(is_demo)::boolean
)
RETURNING *;

-- name: MarkHelpFormConverted :exec
UPDATE help_forms
SET converted_to_complaint = TRUE
WHERE help_form_id = $1;

-- name: InsertComplaintAllegation :one
INSERT INTO complaint_allegations (
    complaint_id,
    count_number,
    soppec_code,
    claimed_currency,
    claimed_amount,
    ai_suggested_code,
    ai_confidence_score,
    is_demo
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    sqlc.arg(is_demo)::boolean
)
RETURNING *;

-- name: AppendSection53ContemptCount :one
-- Idempotently appends NO_ACC_RESPONSE when 14-day Section 53 deadline expires
INSERT INTO complaint_allegations (
    complaint_id,
    count_number,
    soppec_code,
    claimed_currency,
    claimed_amount
)
SELECT
    $1,
    COALESCE(MAX(count_number), 0) + 1,
    'NO_ACC_RESPONSE',
    'KES',
    0.00
FROM complaint_allegations
WHERE complaint_id = $1
ON CONFLICT (complaint_id) WHERE soppec_code = 'NO_ACC_RESPONSE' DO NOTHING
RETURNING *;

-- name: GetComplaintByID :one
SELECT * FROM complaints
WHERE complaint_id = $1;

-- name: GetComplaintByAccRef :one
SELECT * FROM complaints
WHERE acc_ref_number = $1;

-- name: SignCoIAttestation :one
-- Mandatory digital non-conflict attestation before State Counsel can edit a file
UPDATE complaints
SET coi_attestation_signed_at = NOW(),
    updated_at = NOW()
WHERE complaint_id = $1
  AND assigned_counsel_id = $2
RETURNING *;

-- name: TransitionComplaintState :one
UPDATE complaints
SET current_state = $2::varchar(32),
    updated_at = NOW(),
    closed_at = CASE
        WHEN $2::varchar(32) IN ('CLOSED_NO_PRIMA_FACIE', 'CLOSED_RECONCILED', 'DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED')
        THEN NOW()
        ELSE closed_at
    END
WHERE complaint_id = $1
RETURNING *;

-- name: ListAllegationsByComplaint :many
SELECT * FROM complaint_allegations
WHERE complaint_id = $1
ORDER BY count_number ASC;

-- name: SubmitRespondentCountReply :one
UPDATE complaint_allegations
SET respondent_plea_posture = $2,
    respondent_reply_text = $3
WHERE allegation_id = $1
  AND complaint_id = $4
RETURNING *;

-- name: InsertIHADRMediationNote :one
-- Executed inside WithRLSContext(MEDIATOR) — Kernel RLS blocks non-mediators
INSERT INTO ihadr_mediation_notes (
    complaint_id,
    mediator_officer_id,
    without_prejudice_notes_enc,
    settlement_offer_kes,
    session_outcome
) SELECT sqlc.arg(complaint_id)::uuid, officer_id, sqlc.arg(without_prejudice_notes_enc)::bytea,
    sqlc.narg(settlement_offer_kes)::numeric, sqlc.arg(session_outcome)::varchar
FROM staff_officers
WHERE officer_id = sqlc.arg(mediator_officer_id)
  AND keycloak_sub = current_setting('app.user_sub', true)
  AND role_code = 'MEDIATOR' AND is_active
RETURNING *;

-- name: ListIHADRNotesByComplaint :many
-- Returns 0 rows if app.user_role is PROSECUTOR/COUNSEL/CLERK due to FORCE ROW LEVEL SECURITY
SELECT * FROM ihadr_mediation_notes
WHERE complaint_id = $1
ORDER BY session_date DESC;

-- name: GetQuarterlyAccScorecard :one
-- Explicit columns: avg_citizen_csat_score is NULL until the first CSAT reply and is
-- not part of the published 16-field scorecard, so it is not selected here.
SELECT
    computed_at,
    active_running_files,
    walkin_counter_logs,
    total_registered_complaints,
    cogs_requests_received,
    cogs_approved_count,
    cogs_denied_count,
    ihadr_referred_count,
    ihadr_settled_count,
    ihadr_escalated_count,
    total_recovered_kes,
    dt_filings_count,
    dt_total_dispositions,
    active_suspensions_count,
    active_strikeoffs_count,
    outreach_events_count,
    outreach_students_reached
FROM mv_quarterly_acc_scorecard
WHERE singleton_id = 1;

-- name: ListSoppecCategoryBreakdown :many
SELECT * FROM v_soppec_category_breakdown;

-- name: ListCountyRawDistribution :many
SELECT * FROM v_county_raw_distribution;

-- name: SetLocalSearchThreshold :exec
SELECT set_config('pg_trgm.word_similarity_threshold', '0.30', true);
