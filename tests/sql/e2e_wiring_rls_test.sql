-- E2E wiring database proofs (run against a database with migrations 001-006 applied).
-- Fixtures are created as the superuser; every assertion runs as the non-superuser
-- application role accmis_app_user (NOBYPASSRLS), exactly as core-go connects.
-- Any failed assertion raises an exception, so psql -v ON_ERROR_STOP=1 exits non-zero.
-- Fixture names are plainly synthetic.

\set ON_ERROR_STOP 1

BEGIN;
INSERT INTO kenya_counties (county_code, county_name, office_region_id)
VALUES (47, 'Nairobi (synthetic test)', 'NAIROBI_HQ')
ON CONFLICT (county_code) DO NOTHING;

INSERT INTO staff_officers (keycloak_sub, staff_number, full_name, role_code, office_region_id)
VALUES ('test-mediator-sub', 'TEST-MED-1', 'Test Mediator (synthetic)', 'MEDIATOR', 'NAIROBI_HQ')
ON CONFLICT (keycloak_sub) DO NOTHING;

INSERT INTO help_forms (help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code)
VALUES ('00000000-0000-7000-8000-000000000001', 'ECITIZEN', repeat('a', 64), ''::bytea, 'synthetic narrative', 47)
ON CONFLICT DO NOTHING;

INSERT INTO complaints (complaint_id, acc_ref_number, help_form_id, incident_date, county_code)
VALUES ('00000000-0000-7000-8000-0000000000c1', 'ACC/2099/00001', '00000000-0000-7000-8000-000000000001', DATE '2026-01-01', 47)
ON CONFLICT DO NOTHING;
COMMIT;

SET ROLE accmis_app_user;

-- 1. IHADR firewall: a mediator can write a note through the policy.
BEGIN;
SELECT set_config('app.current_role', 'MEDIATOR', true), set_config('app.user_sub', 'test-mediator-sub', true);
INSERT INTO ihadr_mediation_notes (complaint_id, mediator_officer_id, without_prejudice_notes_enc)
SELECT '00000000-0000-7000-8000-0000000000c1', officer_id, '\x01'::bytea
FROM staff_officers WHERE keycloak_sub = 'test-mediator-sub';
COMMIT;

-- 2. COUNSEL, PROSECUTOR, CLERK and "no role" read zero rows.
DO $$
DECLARE
    r TEXT;
    n BIGINT;
BEGIN
    FOREACH r IN ARRAY ARRAY['COUNSEL', 'PROSECUTOR', 'CLERK', ''] LOOP
        PERFORM set_config('app.current_role', r, true);
        PERFORM set_config('app.user_role', '', true);
        SELECT count(*) INTO n FROM ihadr_mediation_notes;
        IF n <> 0 THEN
            RAISE EXCEPTION 'FAIL: role % read % IHADR note(s)', r, n;
        END IF;
    END LOOP;
    PERFORM set_config('app.current_role', 'MEDIATOR', true);
    SELECT count(*) INTO n FROM ihadr_mediation_notes;
    IF n < 1 THEN
        RAISE EXCEPTION 'FAIL: mediator cannot read the note it wrote';
    END IF;
    RAISE NOTICE 'PASS: IHADR firewall (prosecutor/counsel/clerk/none = 0 rows, mediator = % rows)', n;
END $$;

-- 3. Legacy setting name still honoured (001 callers set app.user_role only).
DO $$
DECLARE n BIGINT;
BEGIN
    PERFORM set_config('app.current_role', '', true);
    PERFORM set_config('app.user_role', 'PROSECUTOR', true);
    SELECT count(*) INTO n FROM ihadr_mediation_notes;
    IF n <> 0 THEN
        RAISE EXCEPTION 'FAIL: legacy app.user_role=PROSECUTOR read % rows', n;
    END IF;
    RAISE NOTICE 'PASS: legacy app.user_role path also returns 0 rows to PROSECUTOR';
END $$;

-- 4. An auditor may read but may not write.
DO $$
BEGIN
    PERFORM set_config('app.current_role', 'AUDITOR', true);
    BEGIN
        INSERT INTO ihadr_mediation_notes (complaint_id, mediator_officer_id, without_prejudice_notes_enc)
        SELECT '00000000-0000-7000-8000-0000000000c1', officer_id, '\x02'::bytea
        FROM staff_officers WHERE keycloak_sub = 'test-mediator-sub';
        RAISE EXCEPTION 'FAIL: AUDITOR wrote an IHADR note';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: AUDITOR write rejected by WITH CHECK';
    END;
END $$;

-- 5. Maker and checker cannot be the same sub (database constraint, not handler logic).
DO $$
BEGIN
    PERFORM set_config('app.current_role', 'SUPERVISOR', true);
    BEGIN
        INSERT INTO case_approvals (complaint_id, maker_sub, checker_sub, target_disposition, decision, decided_at)
        VALUES ('00000000-0000-7000-8000-0000000000c1', 'same-officer', 'same-officer', 'CLOSED_NO_PRIMA_FACIE', 'APPROVED', NOW());
        RAISE EXCEPTION 'FAIL: maker approved own recommendation';
    EXCEPTION WHEN check_violation THEN
        RAISE NOTICE 'PASS: maker = checker rejected by case_approvals_maker_is_not_checker';
    END;
END $$;

-- 6. Section 53 deadline: NULL until service, then exactly service + 14 days, first service wins.
DO $$
DECLARE
    due TIMESTAMPTZ;
    served TIMESTAMPTZ := TIMESTAMPTZ '2026-12-01 09:15:00+00';
BEGIN
    SELECT s53_response_deadline_at INTO due FROM complaints WHERE complaint_id = '00000000-0000-7000-8000-0000000000c1';
    IF due IS NOT NULL THEN
        RAISE EXCEPTION 'FAIL: deadline % set before service', due;
    END IF;
    UPDATE complaints SET s53_notice_served_at = served
    WHERE complaint_id = '00000000-0000-7000-8000-0000000000c1' AND s53_notice_served_at IS NULL;
    SELECT s53_response_deadline_at INTO due FROM complaints WHERE complaint_id = '00000000-0000-7000-8000-0000000000c1';
    IF due <> served + INTERVAL '14 days' THEN
        RAISE EXCEPTION 'FAIL: deadline % <> service + 14 days', due;
    END IF;
    -- A forged direct write of the deadline is recomputed by the trigger.
    UPDATE complaints SET s53_response_deadline_at = served + INTERVAL '90 days'
    WHERE complaint_id = '00000000-0000-7000-8000-0000000000c1';
    SELECT s53_response_deadline_at INTO due FROM complaints WHERE complaint_id = '00000000-0000-7000-8000-0000000000c1';
    IF due <> served + INTERVAL '14 days' THEN
        RAISE EXCEPTION 'FAIL: direct deadline write was not recomputed (%)', due;
    END IF;
    RAISE NOTICE 'PASS: s53 deadline = first service + 14 days (%), not settable directly', due;
END $$;

-- 7. Idempotency: duplicate claim returns no row; completed row needs a stored response.
DO $$
DECLARE n INT;
BEGIN
    INSERT INTO idempotency_keys (actor_sub, key, request_sha256, expires_at)
    VALUES ('anonymous', 'test-key-0001', repeat('b', 64), NOW() + INTERVAL '1 day');
    INSERT INTO idempotency_keys (actor_sub, key, request_sha256, expires_at)
    VALUES ('anonymous', 'test-key-0001', repeat('c', 64), NOW() + INTERVAL '1 day')
    ON CONFLICT (actor_sub, key) DO NOTHING;
    GET DIAGNOSTICS n = ROW_COUNT;
    IF n <> 0 THEN
        RAISE EXCEPTION 'FAIL: a second claim of the same key succeeded';
    END IF;
    BEGIN
        UPDATE idempotency_keys SET status = 'COMPLETED' WHERE key = 'test-key-0001';
        RAISE EXCEPTION 'FAIL: COMPLETED without a stored response was accepted';
    EXCEPTION WHEN check_violation THEN
        RAISE NOTICE 'PASS: idempotency key claim is exclusive and completion requires a stored response';
    END;
END $$;

-- 8. The application role cannot rewrite the audit chain.
DO $$
BEGIN
    BEGIN
        UPDATE audit_merkle_log SET actor_sub = 'x';
        RAISE EXCEPTION 'FAIL: app role updated audit_merkle_log';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: audit_merkle_log UPDATE denied to accmis_app_user';
    END;
END $$;

-- 9. Scorecard refresh: allowed only through the SECURITY DEFINER function.
DO $$
BEGIN
    PERFORM accmis_refresh_quarterly_scorecard();
    BEGIN
        REFRESH MATERIALIZED VIEW mv_quarterly_acc_scorecard;
        RAISE EXCEPTION 'FAIL: app role refreshed the view directly';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: scorecard refreshes via accmis_refresh_quarterly_scorecard(); direct REFRESH denied';
    END;
END $$;

RESET ROLE;
