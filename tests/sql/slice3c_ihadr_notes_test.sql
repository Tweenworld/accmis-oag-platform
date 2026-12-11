-- SLICE 3C DATABASE PROOFS: IHADR Without Prejudice RLS for every role and
-- append-only immutability. Run after migrations 001-011.
-- Everything runs in ONE transaction rolled back at the end.
\set ON_ERROR_STOP 1

BEGIN;

INSERT INTO kenya_counties (county_code, county_name, office_region_id)
VALUES (47, 'Nairobi (synthetic test)', 'NAIROBI_HQ')
ON CONFLICT (county_code) DO NOTHING;

INSERT INTO staff_officers (officer_id, keycloak_sub, staff_number, full_name, role_code, office_region_id)
VALUES ('00000000-0000-7000-8000-000000000d01', 'test-slice3c-mediator-sub', 'TEST-MD-01', 'Test Mediator (synthetic)', 'MEDIATOR', 'NAIROBI_HQ')
ON CONFLICT (officer_id) DO NOTHING;

INSERT INTO help_forms (help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code)
VALUES ('00000000-0000-7000-8000-000000000d02', 'PUBLIC_WEB', repeat('e', 64), ''::bytea, 'Synthetic IHADR test form.', 47)
ON CONFLICT (help_form_id) DO NOTHING;

INSERT INTO complaints (complaint_id, acc_ref_number, help_form_id, incident_date, county_code, current_state)
VALUES ('00000000-0000-7000-8000-000000000d03', 'ACC/2099/00401', '00000000-0000-7000-8000-000000000d02', DATE '2026-01-01', 47, 'IHADR_ACTIVE')
ON CONFLICT (complaint_id) DO NOTHING;

SET LOCAL ROLE accmis_app_user;

-- 1. MEDIATOR writes and reads an encrypted note.
DO $$
DECLARE n BIGINT;
BEGIN
    PERFORM set_config('app.user_role', 'MEDIATOR', true);
    PERFORM set_config('app.current_role', 'MEDIATOR', true);
    PERFORM set_config('app.user_sub', 'test-slice3c-mediator-sub', true);
    PERFORM set_config('app.actor_sub', 'test-slice3c-mediator-sub', true);

    INSERT INTO ihadr_mediation_notes (
        note_id, complaint_id, mediator_officer_id, without_prejudice_notes_enc,
        session_outcome, wrapped_dek, key_version, nonce, ciphertext, aad_sha256, created_by_sub
    ) VALUES (
        '00000000-0000-7000-8000-000000000d04',
        '00000000-0000-7000-8000-000000000d03',
        '00000000-0000-7000-8000-000000000d01',
        '\xdeadbeef'::bytea,
        'IN_PROGRESS',
        'local:test',
        'local-fallback-v1',
        '\x000102030405060708090a0b'::bytea,
        '\xdeadbeef'::bytea,
        repeat('a', 64),
        'test-slice3c-mediator-sub'
    );
    SELECT count(*) INTO n FROM ihadr_mediation_notes WHERE complaint_id = '00000000-0000-7000-8000-000000000d03';
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: MEDIATOR sees % notes (expected 1)', n; END IF;
    RAISE NOTICE 'PASS: MEDIATOR writes and reads IHADR note';
END $$;

-- 2. AUDITOR reads 1 row, but INSERT is denied by RLS WITH CHECK.
DO $$
DECLARE n BIGINT; denied BOOLEAN := FALSE;
BEGIN
    PERFORM set_config('app.user_role', 'AUDITOR', true);
    PERFORM set_config('app.current_role', 'AUDITOR', true);
    SELECT count(*) INTO n FROM ihadr_mediation_notes WHERE complaint_id = '00000000-0000-7000-8000-000000000d03';
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: AUDITOR sees % notes (expected 1)', n; END IF;
    BEGIN
        INSERT INTO ihadr_mediation_notes (
            complaint_id, mediator_officer_id, without_prejudice_notes_enc, session_outcome
        ) VALUES (
            '00000000-0000-7000-8000-000000000d03', '00000000-0000-7000-8000-000000000d01', '\x00'::bytea, 'IN_PROGRESS'
        );
    EXCEPTION WHEN insufficient_privilege THEN
        denied := TRUE;
    END;
    IF NOT denied THEN RAISE EXCEPTION 'FAIL: AUDITOR INSERT must be denied by RLS'; END IF;
    RAISE NOTICE 'PASS: AUDITOR reads 1 row and INSERT is denied';
END $$;

-- 3. COUNSEL, PROSECUTOR, CLERK, ADVOCATE, SUPERVISOR, COMMISSIONER, ADMIN, CITIZEN, and empty role read 0 rows and cannot write.
DO $$
DECLARE
    r TEXT;
    n BIGINT;
    denied BOOLEAN;
BEGIN
    FOREACH r IN ARRAY ARRAY['COUNSEL', 'PROSECUTOR', 'CLERK', 'ADVOCATE', 'SUPERVISOR', 'COMMISSIONER', 'ADMIN', 'CITIZEN', ''] LOOP
        PERFORM set_config('app.user_role', r, true);
        PERFORM set_config('app.current_role', r, true);
        SELECT count(*) INTO n FROM ihadr_mediation_notes WHERE complaint_id = '00000000-0000-7000-8000-000000000d03';
        IF n <> 0 THEN RAISE EXCEPTION 'FAIL: role % read % IHADR note(s) (expected 0)', r, n; END IF;

        denied := FALSE;
        BEGIN
            INSERT INTO ihadr_mediation_notes (
                complaint_id, mediator_officer_id, without_prejudice_notes_enc, session_outcome
            ) VALUES (
                '00000000-0000-7000-8000-000000000d03', '00000000-0000-7000-8000-000000000d01', '\x00'::bytea, 'IN_PROGRESS'
            );
        EXCEPTION WHEN insufficient_privilege THEN
            denied := TRUE;
        END;
        IF NOT denied THEN RAISE EXCEPTION 'FAIL: role % INSERT must be denied', r; END IF;
    END LOOP;
    RAISE NOTICE 'PASS: all 9 non-mediator roles read 0 rows and cannot insert';
END $$;

-- 4. Append-only: UPDATE and DELETE denied even for MEDIATOR and owner.
RESET ROLE;
DO $$
DECLARE denied BOOLEAN := FALSE;
BEGIN
    BEGIN
        UPDATE ihadr_mediation_notes SET session_outcome = 'SETTLED' WHERE note_id = '00000000-0000-7000-8000-000000000d04';
    EXCEPTION WHEN insufficient_privilege THEN
        denied := TRUE;
    END;
    IF NOT denied THEN RAISE EXCEPTION 'FAIL: UPDATE on ihadr_mediation_notes must be blocked by trigger'; END IF;

    denied := FALSE;
    BEGIN
        DELETE FROM ihadr_mediation_notes WHERE note_id = '00000000-0000-7000-8000-000000000d04';
    EXCEPTION WHEN insufficient_privilege THEN
        denied := TRUE;
    END;
    IF NOT denied THEN RAISE EXCEPTION 'FAIL: DELETE on ihadr_mediation_notes must be blocked by trigger'; END IF;
    RAISE NOTICE 'PASS: append-only trigger blocks UPDATE and DELETE even for owner';
END $$;

DO $$ BEGIN RAISE NOTICE 'PASS: slice 3c ihadr notes suite completed (all fixtures rolled back)'; END $$;
ROLLBACK;
