-- name: GetActiveStaffOfficerBySub :one
SELECT
    officer_id,
    keycloak_sub,
    staff_number,
    full_name,
    role_code,
    office_region_id,
    is_active
FROM staff_officers
WHERE keycloak_sub = $1
  AND is_active = TRUE
LIMIT 1;

-- name: ListWorkbenchCases :many
SELECT
    c.complaint_id,
    c.acc_ref_number,
    c.current_state,
    c.security_tier,
    c.office_region_id,
    c.s53_notice_served_at,
    c.s53_response_deadline_at,
    c.coi_attestation_signed_at,
    c.created_at,
    c.is_demo,
    COALESCE(a.full_name, '') AS respondent_name,
    COALESCE(a.p105_roll_number, '') AS respondent_roll_number
FROM complaints c
LEFT JOIN advocates a ON a.advocate_id = c.primary_advocate_id
WHERE c.current_state NOT IN ('STAGED', 'LEGACY_STAGED')
  AND (
      c.security_tier = 'STANDARD'
      OR $1::text = ANY(c.ethical_wall_panel_subs)
  )
ORDER BY c.created_at DESC
LIMIT $2;

-- name: GetComplaintForIHADRNote :one
SELECT
    c.complaint_id,
    c.acc_ref_number,
    c.current_state,
    c.security_tier,
    c.ethical_wall_panel_subs,
    c.coi_attestation_signed_at,
    c.is_demo,
    COALESCE(a.law_firm_reg_no, '') AS respondent_law_firm_reg_no
FROM complaints c
LEFT JOIN advocates a ON a.advocate_id = c.primary_advocate_id
WHERE c.complaint_id = $1
LIMIT 1;

-- name: HasOfficerConflictWithFirm :one
SELECT EXISTS (
    SELECT 1
    FROM officer_conflict_registry ocr
    WHERE ocr.officer_id = $1
      AND ocr.law_firm_reg_no = $2
) AS has_conflict;

-- name: InsertEncryptedIHADRNote :one
INSERT INTO ihadr_mediation_notes (
    note_id,
    complaint_id,
    mediator_officer_id,
    without_prejudice_notes_enc,
    settlement_offer_kes,
    session_outcome,
    wrapped_dek,
    key_version,
    nonce,
    ciphertext,
    aad_sha256,
    created_by_sub,
    is_demo
) VALUES (
    $1,
    $2,
    $3,
    $4,
    $5,
    $6,
    $7,
    $8,
    $9,
    $10,
    $11,
    $12,
    $13
)
RETURNING
    note_id,
    complaint_id,
    mediator_officer_id,
    session_date,
    settlement_offer_kes,
    session_outcome,
    key_version,
    created_by_sub,
    created_at,
    is_demo;

-- name: ListEncryptedIHADRNotes :many
SELECT
    note_id,
    complaint_id,
    mediator_officer_id,
    session_date,
    settlement_offer_kes,
    session_outcome,
    wrapped_dek,
    key_version,
    nonce,
    ciphertext,
    aad_sha256,
    created_by_sub,
    created_at,
    is_demo
FROM ihadr_mediation_notes
WHERE complaint_id = $1
  AND wrapped_dek IS NOT NULL
  AND nonce IS NOT NULL
  AND ciphertext IS NOT NULL
ORDER BY created_at DESC, note_id DESC;
