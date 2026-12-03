-- name: GetAdvocateCoGSClearanceFacts :one
-- Single-round-trip indexed evaluation for Constitution Art. 47 & High Court s.62 stays (R09, R21)
SELECT
    a.advocate_id,
    a.p105_roll_number,
    a.full_name,
    a.lsk_practising_status,
    EXISTS (
        SELECT 1 FROM v_active_advocate_sanctions s
        WHERE s.advocate_id = a.advocate_id
    ) AS has_enforced_sanction,
    EXISTS (
        SELECT 1 FROM complaint_allegations ca
        JOIN complaints c ON ca.complaint_id = c.complaint_id
        WHERE c.primary_advocate_id = a.advocate_id
          AND ca.soppec_code = 'NO_ACC_RESPONSE'
          AND ca.outcome_status = 'OPEN'
    ) AS has_unanswered_s53_contempt,
    EXISTS (
        SELECT 1 FROM complaints c
        WHERE c.primary_advocate_id = a.advocate_id
          AND c.current_state IN ('AWAITING_COMMISSION_SITTING', 'TRIBUNAL_PROSECUTION')
    ) AS has_pending_tribunal_prosecution
FROM advocates a
WHERE a.advocate_id = $1;

-- name: InsertCoGSRequest :one
INSERT INTO cogs_requests (
    advocate_id,
    certificate_serial,
    ecitizen_payment_ref,
    status,
    denial_reason_code,
    issued_at,
    expires_at
) VALUES (
    sqlc.arg(advocate_id),
    CASE WHEN sqlc.arg(status)::varchar = 'APPROVED' THEN
        'COGS-' || EXTRACT(YEAR FROM NOW())::TEXT || '-' || LPAD(NEXTVAL('cogs_certificate_serial_seq')::TEXT, 5, '0') END,
    sqlc.arg(ecitizen_payment_ref), sqlc.arg(status), sqlc.narg(denial_reason_code), sqlc.narg(issued_at), sqlc.narg(expires_at)
)
RETURNING *;

-- name: GetCoGSRequestByID :one
SELECT * FROM cogs_requests WHERE cogs_id = $1;

-- name: ApproveCoGSRequest :one
UPDATE cogs_requests
SET status = 'APPROVED',
    signed_pdf_worm_key = $2,
    qr_cbor_signature_hex = $3
WHERE cogs_id = $1
RETURNING *;

-- name: LockCoGSClearanceInputs :exec
-- Read clearance in a subsequent statement so it sees writers that committed while this waited.
SELECT advocate_id FROM advocates WHERE advocate_id = $1 FOR SHARE;

-- name: PrepareManuallyApprovedCoGS :execrows
UPDATE cogs_requests
SET status = 'APPROVED',
    certificate_serial = 'COGS-' || EXTRACT(YEAR FROM NOW())::TEXT || '-' ||
        LPAD(NEXTVAL('cogs_certificate_serial_seq')::TEXT, 5, '0'),
    issued_at = NOW(),
    expires_at = NOW() + INTERVAL '2160 hours'
WHERE cogs_id = $1 AND advocate_id = $2 AND status = 'PENDING_REVIEW'
  AND signed_pdf_worm_key IS NULL AND qr_cbor_signature_hex IS NULL;

-- name: ClaimUnsignedCoGS :one
UPDATE cogs_requests SET status = 'APPROVED'
WHERE cogs_id = $1 AND advocate_id = $2 AND status = 'APPROVED'
  AND signed_pdf_worm_key IS NULL AND qr_cbor_signature_hex IS NULL
RETURNING *;
