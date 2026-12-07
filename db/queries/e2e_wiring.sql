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
