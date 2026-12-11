-- ACCMIS E2E WIRING QUERIES — idempotency, outbox, public verification, scorecard cells
-- Compiled by sqlc v1.31.1. Schema additions live in db/migrations/006_e2e_wiring.sql.

-- =============================================================================
-- PUBLIC CoGS VERIFICATION (R08)
-- =============================================================================
-- name: GetCoGSVerificationBySerial :one
SELECT
    c.cogs_id,
    c.certificate_serial,
    c.status,
    c.issued_at,
    c.expires_at,
    c.is_demo,
    c.qr_cbor_signature_hex,
    c.qr_cbor_base45_token,
    a.full_name,
    a.p105_roll_number,
    a.lsk_practising_status,
    EXISTS (
        SELECT 1 FROM v_active_advocate_sanctions s
        WHERE s.advocate_id = a.advocate_id
    ) AS has_enforced_sanction
FROM cogs_requests c
JOIN advocates a ON a.advocate_id = c.advocate_id
WHERE c.certificate_serial = sqlc.arg(certificate_serial)::varchar;

-- =============================================================================
-- IDEMPOTENCY (R44 / web replay)
-- =============================================================================
-- name: TryClaimIdempotencyKey :one
INSERT INTO idempotency_keys (actor_sub, key, request_sha256, status, expires_at)
VALUES (
    sqlc.arg(actor_sub)::varchar,
    sqlc.arg(key)::varchar,
    sqlc.arg(request_sha256)::char(64),
    'IN_PROGRESS',
    NOW() + INTERVAL '24 hours'
)
ON CONFLICT (actor_sub, key) DO NOTHING
RETURNING *;

-- name: GetIdempotencyKey :one
SELECT *
FROM idempotency_keys
WHERE actor_sub = sqlc.arg(actor_sub)::varchar
  AND key = sqlc.arg(key)::varchar;

-- name: CompleteIdempotencyKey :execrows
UPDATE idempotency_keys
SET status = 'COMPLETED',
    response_status = sqlc.arg(response_status)::int,
    response_json = sqlc.arg(response_json)::jsonb
WHERE actor_sub = sqlc.arg(actor_sub)::varchar
  AND key = sqlc.arg(key)::varchar;

-- =============================================================================
-- TRANSACTIONAL OUTBOX
-- =============================================================================
-- name: InsertOutboxEvent :one
INSERT INTO outbox (aggregate_id, kind, payload_json)
VALUES (
    sqlc.arg(aggregate_id)::uuid,
    sqlc.arg(kind)::varchar,
    sqlc.arg(payload_json)::jsonb
)
RETURNING *;

-- name: ListPendingOutboxEvents :many
SELECT *
FROM outbox
WHERE published_at IS NULL
  AND next_attempt_at <= NOW()
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_size)::int;

-- name: MarkOutboxPublished :exec
UPDATE outbox
SET published_at = NOW(),
    attempts = attempts + 1,
    last_error = NULL
WHERE outbox_id = sqlc.arg(outbox_id)::uuid
  AND published_at IS NULL;

-- name: MarkOutboxAttemptFailed :exec
UPDATE outbox
SET attempts = attempts + 1,
    last_error = left(sqlc.arg(last_error)::text, 500),
    next_attempt_at = NOW() + make_interval(secs => LEAST(300, 1 << LEAST(attempts + 1, 8)))
WHERE outbox_id = sqlc.arg(outbox_id)::uuid
  AND published_at IS NULL;

-- name: RecordSection53Service :one
-- First confirmed service wins; later channel confirmations never move the deadline.
UPDATE complaints
SET s53_notice_served_at = sqlc.arg(served_at)::timestamptz,
    updated_at = NOW()
WHERE complaint_id = sqlc.arg(complaint_id)::uuid
  AND s53_notice_served_at IS NULL
RETURNING s53_notice_served_at, s53_response_deadline_at;

-- =============================================================================
-- REGISTRATION REFERENCE
-- =============================================================================
-- name: NextAccRefNumber :one
SELECT format(
    'ACC/%s/%s',
    sqlc.arg(ref_year)::int::text,
    lpad(nextval('acc_ref_number_seq')::text, 5, '0')
)::text AS acc_ref_number;

-- =============================================================================
-- APPEND-ONLY AUDIT CHAIN (R30) — callers hold pg_advisory_xact_lock('audit_merkle_log')
-- =============================================================================
-- name: GetLastAuditEntryHash :one
SELECT entry_hash
FROM audit_merkle_log
ORDER BY seq_id DESC
LIMIT 1;

-- name: AppendAuditMerkleEntry :one
INSERT INTO audit_merkle_log (
    actor_sub,
    actor_role,
    break_glass_approver_sub,
    action_type,
    resource_table,
    resource_id,
    diff_payload,
    prev_entry_hash,
    entry_hash,
    occurred_at
) VALUES (
    sqlc.arg(actor_sub),
    sqlc.arg(actor_role),
    sqlc.narg(break_glass_approver_sub),
    sqlc.arg(action_type),
    sqlc.arg(resource_table),
    sqlc.arg(resource_id),
    sqlc.arg(diff_payload)::jsonb,
    sqlc.arg(prev_entry_hash),
    sqlc.arg(entry_hash),
    sqlc.arg(occurred_at)
)
RETURNING *;

-- =============================================================================
-- SCORECARD CELLS (R01, R05) — raw counts only; the Go layer scrubs via the vault.
-- =============================================================================
-- name: ListCountyCellsForScrub :many
SELECT
    county_code,
    county_name,
    office_region_id,
    raw_complaint_count,
    raw_recovered_kes
FROM v_county_raw_distribution
ORDER BY raw_complaint_count DESC, county_code ASC;

-- name: ListSoppecCellsForScrub :many
SELECT
    soppec_code,
    allegation_count,
    total_claimed_kes
FROM v_soppec_category_breakdown
ORDER BY allegation_count DESC, soppec_code ASC;

-- name: GetQuarterlyAccScorecardDemo :one
SELECT * FROM mv_quarterly_acc_scorecard_demo
WHERE singleton_id = 1;

-- name: ListCountyCellsForScrubDemo :many
SELECT
    county_code,
    county_name,
    office_region_id,
    raw_complaint_count,
    raw_recovered_kes
FROM v_county_raw_distribution_demo
ORDER BY raw_complaint_count DESC, county_code ASC;

-- name: ListSoppecCellsForScrubDemo :many
SELECT
    soppec_code,
    allegation_count,
    total_claimed_kes
FROM v_soppec_category_breakdown_demo
ORDER BY allegation_count DESC, soppec_code ASC;

-- =============================================================================
-- SLICE 1 TASK B: SECTION 53 SERVICE OF NOTICE + CORRECTION
-- =============================================================================
-- name: GetComplaintForS53Service :one
SELECT
    complaint_id,
    acc_ref_number,
    current_state,
    created_at,
    s53_notice_served_at,
    s53_service_method,
    s53_service_proof_ref,
    s53_service_recorded_by,
    s53_service_recorded_at,
    s53_response_days,
    s53_response_deadline_at
FROM complaints
WHERE complaint_id = sqlc.arg(complaint_id)::uuid
FOR UPDATE;

-- name: GetS53ResponseWindowDays :one
SELECT COALESCE(
    (
        SELECT (rule_value->>'days')::int
        FROM statutory_rules_bitemporal
        WHERE rule_code = 'S53_RESPONSE_WINDOW_DAYS'
          AND valid_period @> CURRENT_DATE
        LIMIT 1
    ),
    14
)::int AS days;

-- name: RecordSection53ServiceDetails :one
UPDATE complaints
SET s53_notice_served_at = sqlc.arg(served_at)::timestamptz,
    s53_service_method = sqlc.arg(service_method)::varchar,
    s53_service_proof_ref = sqlc.arg(proof_reference)::varchar,
    s53_service_recorded_by = sqlc.arg(recorded_by)::varchar,
    s53_service_recorded_at = NOW(),
    s53_response_days = sqlc.arg(response_days)::int,
    updated_at = NOW()
WHERE complaint_id = sqlc.arg(complaint_id)::uuid
  AND s53_notice_served_at IS NULL
RETURNING
    complaint_id,
    acc_ref_number,
    s53_notice_served_at,
    s53_service_method,
    s53_service_proof_ref,
    s53_service_recorded_by,
    s53_service_recorded_at,
    s53_response_days,
    s53_response_deadline_at;

-- name: CorrectSection53ServiceDetails :one
UPDATE complaints
SET s53_notice_served_at = sqlc.arg(served_at)::timestamptz,
    s53_service_method = sqlc.arg(service_method)::varchar,
    s53_service_proof_ref = sqlc.arg(proof_reference)::varchar,
    s53_service_recorded_by = sqlc.arg(recorded_by)::varchar,
    s53_service_recorded_at = NOW(),
    s53_response_days = sqlc.arg(response_days)::int,
    updated_at = NOW()
WHERE complaint_id = sqlc.arg(complaint_id)::uuid
  AND s53_notice_served_at IS NOT NULL
RETURNING
    complaint_id,
    acc_ref_number,
    s53_notice_served_at,
    s53_service_method,
    s53_service_proof_ref,
    s53_service_recorded_by,
    s53_service_recorded_at,
    s53_response_days,
    s53_response_deadline_at;

-- =============================================================================
-- SLICE 1 TASK C: PUBLIC CASE TRACKER
-- =============================================================================
-- name: GetComplaintForPublicTracker :one
SELECT
    complaint_id,
    acc_ref_number,
    current_state,
    updated_at,
    created_at,
    tracking_key_version,
    is_demo
FROM complaints
WHERE acc_ref_number = sqlc.arg(acc_ref_number)::varchar;

-- =============================================================================
-- SLICE 1 TASK D: CONCURRENT OUTBOX CLAIMING (FOR UPDATE SKIP LOCKED)
-- =============================================================================
-- name: ClaimPendingOutboxEvents :many
SELECT *
FROM outbox
WHERE published_at IS NULL
  AND next_attempt_at <= NOW()
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_size)::int
FOR UPDATE SKIP LOCKED;
