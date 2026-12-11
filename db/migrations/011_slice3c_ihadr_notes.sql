-- ACCMIS SLICE 3C — WORKBENCH & IHADR ENVELOPE-ENCRYPTED MEDIATION NOTES (R06, R30)
-- Idempotent: safe to run on an empty database and re-run on the same database.
-- Schema only; zero demo rows.

BEGIN;

ALTER TABLE ihadr_mediation_notes
    ADD COLUMN IF NOT EXISTS wrapped_dek TEXT,
    ADD COLUMN IF NOT EXISTS key_version VARCHAR(64),
    ADD COLUMN IF NOT EXISTS nonce BYTEA,
    ADD COLUMN IF NOT EXISTS ciphertext BYTEA,
    ADD COLUMN IF NOT EXISTS aad_sha256 CHAR(64),
    ADD COLUMN IF NOT EXISTS created_by_sub VARCHAR(160);

-- Enforce strict append-only immutability on ihadr_mediation_notes:
-- corrections are recorded by inserting a new note.
CREATE OR REPLACE FUNCTION accmis_reject_ihadr_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'ihadr_mediation_notes is append-only (without prejudice); % is forbidden', TG_OP
        USING ERRCODE = '42501';
END;
$$;

DROP TRIGGER IF EXISTS trg_immutable_ihadr_notes ON ihadr_mediation_notes;
CREATE TRIGGER trg_immutable_ihadr_notes
    BEFORE UPDATE OR DELETE ON ihadr_mediation_notes
    FOR EACH ROW EXECUTE FUNCTION accmis_reject_ihadr_mutation();

ALTER TABLE ihadr_mediation_notes ENABLE ROW LEVEL SECURITY;
ALTER TABLE ihadr_mediation_notes FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS ihadr_without_prejudice_firewall ON ihadr_mediation_notes;
CREATE POLICY ihadr_without_prejudice_firewall
    ON ihadr_mediation_notes
    FOR ALL
    USING (accmis_current_role() IN ('MEDIATOR', 'AUDITOR'))
    WITH CHECK (accmis_current_role() = 'MEDIATOR');

REVOKE UPDATE, DELETE ON ihadr_mediation_notes FROM accmis_app_user;
GRANT SELECT, INSERT ON ihadr_mediation_notes TO accmis_app_user;

COMMIT;
