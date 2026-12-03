-- name: AcquireMerkleLogLock :exec
SELECT pg_advisory_xact_lock(hashtext('audit_merkle_log'));

-- name: GetLatestAuditMerkleHash :one
SELECT COALESCE(
    (SELECT entry_hash FROM audit_merkle_log ORDER BY seq_id DESC LIMIT 1),
    repeat('0', 64)
)::char(64) AS prev_entry_hash;

-- name: InsertAuditMerkleLog :one
INSERT INTO audit_merkle_log (
    actor_sub,
    actor_role,
    break_glass_approver_sub,
    action_type,
    resource_table,
    resource_id,
    diff_payload,
    prev_entry_hash,
    entry_hash
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: InsertNotificationServiceLog :one
INSERT INTO notification_service_logs (
    complaint_id,
    recipient_type,
    channel,
    recipient_address_masked,
    provider_message_id,
    delivery_status,
    dispatched_at
) VALUES (
    $1, $2, $3, $4, $5, $6, CASE WHEN $6::varchar = 'DISPATCHED' THEN NOW() END
)
ON CONFLICT (complaint_id, channel, provider_message_id) DO UPDATE
SET delivery_status = CASE WHEN notification_service_logs.delivery_status IN ('FAILED', 'QUEUED')
        THEN EXCLUDED.delivery_status ELSE notification_service_logs.delivery_status END,
    dispatched_at = CASE WHEN notification_service_logs.delivery_status IN ('FAILED', 'QUEUED')
        THEN EXCLUDED.dispatched_at ELSE notification_service_logs.dispatched_at END
RETURNING *;
