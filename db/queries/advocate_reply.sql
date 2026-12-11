-- =============================================================================
-- SLICE 3B: RESPONDENT ADVOCATE CASE VIEW + REPLY (R19, R41)
-- Every query runs inside db.WithRLSContext with role ADVOCATE and app.p105_roll_number
-- bound; the explicit roll/served predicates below repeat what the RLS policies enforce.
-- =============================================================================

-- name: ListAdvocateServedCases :many
SELECT
    c.complaint_id,
    c.acc_ref_number,
    c.current_state,
    c.s53_notice_served_at,
    c.s53_response_deadline_at,
    c.is_demo
FROM complaints c
JOIN advocates a ON a.advocate_id = c.primary_advocate_id
WHERE a.p105_roll_number = sqlc.arg(p105_roll_number)::varchar
  AND c.s53_notice_served_at IS NOT NULL
ORDER BY c.s53_notice_served_at DESC, c.complaint_id DESC
LIMIT 100;

-- name: GetAdvocateCase :one
SELECT
    c.complaint_id,
    c.acc_ref_number,
    c.current_state,
    c.s53_notice_served_at,
    c.s53_response_deadline_at,
    c.s53_response_days,
    c.is_demo,
    hf.narrative_text,
    hf.is_whistleblower_protected,
    hf.whistleblower_token,
    a.p105_roll_number
FROM complaints c
JOIN help_forms hf ON hf.help_form_id = c.help_form_id
JOIN advocates a ON a.advocate_id = c.primary_advocate_id
WHERE c.complaint_id = sqlc.arg(complaint_id)::uuid
  AND a.p105_roll_number = sqlc.arg(p105_roll_number)::varchar
  AND c.s53_notice_served_at IS NOT NULL;

-- name: ListAdvocateCaseAllegations :many
SELECT
    allegation_id,
    count_number,
    soppec_code,
    claimed_currency,
    claimed_amount
FROM complaint_allegations
WHERE complaint_id = sqlc.arg(complaint_id)::uuid
ORDER BY count_number ASC;

-- name: ListRedactionTermsForComplaint :many
SELECT t.term
FROM whistleblower_redaction_terms t
JOIN complaints c ON c.help_form_id = t.help_form_id
WHERE c.complaint_id = sqlc.arg(complaint_id)::uuid
ORDER BY t.term ASC;

-- name: GetLatestAdvocateReply :one
SELECT
    COALESCE(MAX(version), 0)::int AS latest_version,
    COUNT(*)::int AS reply_count
FROM advocate_replies
WHERE complaint_id = sqlc.arg(complaint_id)::uuid;

-- name: InsertAdvocateReply :one
-- version, submitted_at, is_late and is_demo are overwritten by trg_prepare_advocate_reply.
INSERT INTO advocate_replies (
    complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json
) VALUES (
    sqlc.arg(complaint_id)::uuid,
    1,
    sqlc.arg(advocate_sub)::varchar,
    sqlc.arg(p105_roll_number)::varchar,
    sqlc.arg(reply_payload_json)::jsonb
)
RETURNING reply_id, complaint_id, version, is_late, submitted_at, is_demo;

-- name: InsertSafeHarborProposal :one
INSERT INTO safe_harbor_proposals (
    reply_id, complaint_id, advocate_sub, p105_roll_number, total_kes, months, schedule_json
) VALUES (
    sqlc.arg(reply_id)::uuid,
    sqlc.arg(complaint_id)::uuid,
    sqlc.arg(advocate_sub)::varchar,
    sqlc.arg(p105_roll_number)::varchar,
    sqlc.arg(total_kes)::numeric,
    sqlc.arg(months)::int,
    sqlc.arg(schedule_json)::jsonb
)
RETURNING proposal_id, status, created_at;

-- name: GetSafeHarborMonthsRange :one
SELECT
    COALESCE((
        SELECT (rule_value->>'min_months')::int
        FROM statutory_rules_bitemporal
        WHERE rule_code = 'SAFE_HARBOR_MONTHS_RANGE' AND valid_period @> CURRENT_DATE
        LIMIT 1
    ), 1)::int AS min_months,
    COALESCE((
        SELECT (rule_value->>'max_months')::int
        FROM statutory_rules_bitemporal
        WHERE rule_code = 'SAFE_HARBOR_MONTHS_RANGE' AND valid_period @> CURRENT_DATE
        LIMIT 1
    ), 12)::int AS max_months,
    COALESCE((
        SELECT rule_value->>'status'
        FROM statutory_rules_bitemporal
        WHERE rule_code = 'SAFE_HARBOR_MONTHS_RANGE' AND valid_period @> CURRENT_DATE
        LIMIT 1
    ), 'PENDING_COUNSEL_REVIEW')::text AS setting_status;
