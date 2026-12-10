-- SLICE 3B DATABASE PROOFS: advocate row scoping, append-only replies, late flag,
-- safe-harbour schedule invariant. Run after migrations 001-010.
--
-- Everything runs in ONE transaction that is rolled back at the end, so the suite leaves no
-- rows behind. Fixtures are inserted as the superuser; every assertion runs as the
-- non-superuser application role accmis_app_user (NOBYPASSRLS) with the same settings that
-- services/core-go/internal/db/rls_tx.go binds. Fixture names are plainly synthetic.
-- Any failed assertion raises an exception, so psql -v ON_ERROR_STOP=1 exits non-zero.

\set ON_ERROR_STOP 1

BEGIN;

INSERT INTO kenya_counties (county_code, county_name, office_region_id)
VALUES (47, 'Nairobi (synthetic test)', 'NAIROBI_HQ')
ON CONFLICT (county_code) DO NOTHING;

INSERT INTO advocates (advocate_id, p105_roll_number, full_name, registered_email, registered_phone) VALUES
    ('00000000-0000-7000-8000-000000000a01', 'P.105/98001/26', 'Test Advocate A (synthetic)', 'a@example.invalid', '+254700098001'),
    ('00000000-0000-7000-8000-000000000a02', 'P.105/98002/26', 'Test Advocate B (synthetic)', 'b@example.invalid', '+254700098002');

INSERT INTO help_forms (help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code,
                        is_whistleblower_protected, whistleblower_token) VALUES
    ('00000000-0000-7000-8000-000000000b01', 'ECITIZEN', repeat('b', 64), ''::bytea, 'Synthetic narrative naming Test Informant Term.', 47, TRUE, 'INF-2099-001'),
    ('00000000-0000-7000-8000-000000000b02', 'ECITIZEN', repeat('c', 64), ''::bytea, 'Synthetic unserved narrative.', 47, FALSE, NULL),
    ('00000000-0000-7000-8000-000000000b03', 'ECITIZEN', repeat('d', 64), ''::bytea, 'Synthetic overdue narrative.', 47, FALSE, NULL);

-- X: served recently on A.  Y: not served, on A.  Z: served 20 days ago on A (deadline passed).
INSERT INTO complaints (complaint_id, acc_ref_number, help_form_id, primary_advocate_id, incident_date, county_code, current_state) VALUES
    ('00000000-0000-7000-8000-000000000c01', 'ACC/2099/00301', '00000000-0000-7000-8000-000000000b01', '00000000-0000-7000-8000-000000000a01', DATE '2026-01-01', 47, 'PRELIMINARY_INQUIRY'),
    ('00000000-0000-7000-8000-000000000c02', 'ACC/2099/00302', '00000000-0000-7000-8000-000000000b02', '00000000-0000-7000-8000-000000000a01', DATE '2026-01-01', 47, 'PRELIMINARY_INQUIRY'),
    ('00000000-0000-7000-8000-000000000c03', 'ACC/2099/00303', '00000000-0000-7000-8000-000000000b03', '00000000-0000-7000-8000-000000000a01', DATE '2026-01-01', 47, 'PRELIMINARY_INQUIRY');

UPDATE complaints SET s53_notice_served_at = NOW() - INTERVAL '1 day', s53_response_days = 14
WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
UPDATE complaints SET s53_notice_served_at = NOW() - INTERVAL '20 days', s53_response_days = 14
WHERE complaint_id = '00000000-0000-7000-8000-000000000c03';

INSERT INTO complaint_allegations (complaint_id, count_number, soppec_code, claimed_amount) VALUES
    ('00000000-0000-7000-8000-000000000c01', 1, 'WITHHOLDING_FUNDS', 100.00),
    ('00000000-0000-7000-8000-000000000c02', 1, 'WITHHOLDING_FUNDS', 200.00),
    ('00000000-0000-7000-8000-000000000c03', 1, 'WITHHOLDING_FUNDS', 300.00);

INSERT INTO whistleblower_redaction_terms (help_form_id, term, created_by_sub)
VALUES ('00000000-0000-7000-8000-000000000b01', 'Test Informant Term', 'test-counsel-sub');

SET LOCAL ROLE accmis_app_user;

-- 1. Advocate A sees exactly its served complaint; the unserved one is invisible.
DO $$
DECLARE n BIGINT;
BEGIN
    PERFORM set_config('app.current_role', 'ADVOCATE', true);
    PERFORM set_config('app.user_role', 'ADVOCATE', true);
    PERFORM set_config('app.actor_sub', 'test-advocate-a', true);
    PERFORM set_config('app.p105_roll_number', 'P.105/98001/26', true);

    SELECT count(*) INTO n FROM complaints WHERE acc_ref_number LIKE 'ACC/2099/003%';
    IF n <> 2 THEN RAISE EXCEPTION 'FAIL: advocate A sees % fixture complaints (expected 2 served)', n; END IF;
    SELECT count(*) INTO n FROM complaints WHERE complaint_id = '00000000-0000-7000-8000-000000000c02';
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate A sees the unserved complaint'; END IF;
    SELECT count(*) INTO n FROM complaint_allegations WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: advocate A sees % allegations on its served case', n; END IF;
    SELECT count(*) INTO n FROM help_forms WHERE help_form_id = '00000000-0000-7000-8000-000000000b01';
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: advocate A cannot read its served help form'; END IF;
    SELECT count(*) INTO n FROM help_forms WHERE help_form_id = '00000000-0000-7000-8000-000000000b02';
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate A reads the unserved help form'; END IF;
    SELECT count(*) INTO n
    FROM complaints c
    LEFT JOIN advocates a ON a.advocate_id = c.primary_advocate_id
    WHERE a.p105_roll_number IS DISTINCT FROM 'P.105/98001/26' OR c.s53_notice_served_at IS NULL;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate A sees % complaint(s) of other advocates or unserved', n; END IF;
    RAISE NOTICE 'PASS: advocate A sees only its served complaints (unserved = 0 rows)';
END $$;

-- 2. Advocate A writes reply versions 1 and 2 on X; Z is flagged late by server time.
DO $$
DECLARE v INT; late BOOLEAN; demo BOOLEAN; rid UUID;
BEGIN
    INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json, is_late)
    VALUES ('00000000-0000-7000-8000-000000000c01', 99, 'test-advocate-a', 'P.105/98001/26', '{"counts": []}', TRUE)
    RETURNING version, is_late INTO v, late;
    IF v <> 1 OR late THEN RAISE EXCEPTION 'FAIL: first reply got version % late %', v, late; END IF;

    INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json)
    VALUES ('00000000-0000-7000-8000-000000000c01', 1, 'test-advocate-a', 'P.105/98001/26', '{"counts": []}')
    RETURNING version, reply_id INTO v, rid;
    IF v <> 2 THEN RAISE EXCEPTION 'FAIL: second reply got version % (expected 2)', v; END IF;

    INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json, is_late)
    VALUES ('00000000-0000-7000-8000-000000000c03', 1, 'test-advocate-a', 'P.105/98001/26', '{"counts": []}', FALSE)
    RETURNING is_late, is_demo INTO late, demo;
    IF NOT late THEN RAISE EXCEPTION 'FAIL: reply after the deadline was not flagged late'; END IF;
    IF demo THEN RAISE EXCEPTION 'FAIL: reply on a real complaint inherited is_demo = true'; END IF;

    -- Safe-harbour: schedule must sum to total with `months` entries.
    BEGIN
        INSERT INTO safe_harbor_proposals (reply_id, complaint_id, advocate_sub, p105_roll_number, total_kes, months, schedule_json)
        VALUES (rid, '00000000-0000-7000-8000-000000000c01', 'test-advocate-a', 'P.105/98001/26', 100.00, 3, '["33.33","33.33","33.33"]');
        RAISE EXCEPTION 'FAIL: schedule summing to 99.99 accepted for total 100.00';
    EXCEPTION WHEN check_violation THEN
        RAISE NOTICE 'PASS: safe-harbour schedule that does not sum to total rejected';
    END;
    INSERT INTO safe_harbor_proposals (reply_id, complaint_id, advocate_sub, p105_roll_number, total_kes, months, schedule_json)
    VALUES (rid, '00000000-0000-7000-8000-000000000c01', 'test-advocate-a', 'P.105/98001/26', 100.00, 3, '["33.33","33.33","33.34"]');

    -- Spoofed advocate_sub is rejected by the insert policy.
    BEGIN
        INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json)
        VALUES ('00000000-0000-7000-8000-000000000c01', 1, 'someone-else', 'P.105/98001/26', '{}');
        RAISE EXCEPTION 'FAIL: reply with a spoofed advocate_sub accepted';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: reply with spoofed advocate_sub rejected by RLS';
    END;

    -- Unserved complaint: no reply.
    BEGIN
        INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json)
        VALUES ('00000000-0000-7000-8000-000000000c02', 1, 'test-advocate-a', 'P.105/98001/26', '{}');
        RAISE EXCEPTION 'FAIL: reply on an unserved complaint accepted';
    EXCEPTION WHEN check_violation OR insufficient_privilege THEN
        RAISE NOTICE 'PASS: reply on an unserved complaint rejected';
    END;

    -- Advocates never write case tables.
    BEGIN
        UPDATE complaints SET updated_at = NOW() WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
        RAISE EXCEPTION 'FAIL: advocate updated a complaint';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: advocate complaint update rejected by WITH CHECK';
    END;

    RAISE NOTICE 'PASS: versions 1,2 assigned by the database; late flag set from server time on the overdue case';
END $$;

-- 3. Replies are append-only for the application role.
DO $$
BEGIN
    BEGIN
        UPDATE advocate_replies SET reply_payload_json = '{"tampered": true}'
        WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
        RAISE EXCEPTION 'FAIL: application role updated an advocate reply';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: UPDATE on advocate_replies denied';
    END;
    BEGIN
        DELETE FROM advocate_replies WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
        RAISE EXCEPTION 'FAIL: application role deleted an advocate reply';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: DELETE on advocate_replies denied';
    END;
END $$;

-- 4. Advocate B (second roll) sees 0 rows of A's case on every table.
DO $$
DECLARE n BIGINT;
BEGIN
    PERFORM set_config('app.actor_sub', 'test-advocate-b', true);
    PERFORM set_config('app.p105_roll_number', 'P.105/98002/26', true);

    SELECT count(*) INTO n FROM complaints WHERE acc_ref_number LIKE 'ACC/2099/003%';
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees % of A''s complaints', n; END IF;
    SELECT count(*) INTO n FROM complaint_allegations WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees % of A''s allegations', n; END IF;
    SELECT count(*) INTO n FROM help_forms WHERE help_form_id = '00000000-0000-7000-8000-000000000b01';
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees A''s help form'; END IF;
    SELECT count(*) INTO n FROM advocate_replies;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees % replies', n; END IF;
    SELECT count(*) INTO n FROM safe_harbor_proposals;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees % proposals', n; END IF;
    SELECT count(*) INTO n FROM whistleblower_redaction_terms;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: advocate B sees % redaction terms', n; END IF;

    BEGIN
        INSERT INTO advocate_replies (complaint_id, version, advocate_sub, p105_roll_number, reply_payload_json)
        VALUES ('00000000-0000-7000-8000-000000000c01', 1, 'test-advocate-b', 'P.105/98002/26', '{}');
        RAISE EXCEPTION 'FAIL: advocate B replied on A''s case';
    EXCEPTION WHEN check_violation OR insufficient_privilege THEN
        NULL;
    END;
    RAISE NOTICE 'PASS: second advocate sees 0 rows on complaints, allegations, help forms, replies, proposals, terms and cannot reply';
END $$;

-- 5. ADVOCATE with no roll bound sees no complaint at all.
DO $$
DECLARE n BIGINT;
BEGIN
    PERFORM set_config('app.p105_roll_number', '', true);
    SELECT count(*) INTO n FROM complaints;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: ADVOCATE without roll sees % complaints', n; END IF;
    RAISE NOTICE 'PASS: ADVOCATE without a roll number sees 0 complaints';
END $$;

-- 6. Other roles keep their previous visibility; staff read replies, clerks do not.
DO $$
DECLARE n BIGINT; r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['COUNSEL', 'CLERK', 'CITIZEN', ''] LOOP
        PERFORM set_config('app.current_role', r, true);
        PERFORM set_config('app.user_role', r, true);
        SELECT count(*) INTO n FROM complaints WHERE acc_ref_number LIKE 'ACC/2099/003%';
        IF n <> 3 THEN RAISE EXCEPTION 'FAIL: role "%" sees % fixture complaints (expected 3)', r, n; END IF;
    END LOOP;

    PERFORM set_config('app.current_role', 'COUNSEL', true);
    PERFORM set_config('app.user_role', 'COUNSEL', true);
    SELECT count(*) INTO n FROM advocate_replies WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
    IF n <> 2 THEN RAISE EXCEPTION 'FAIL: COUNSEL sees % replies (expected 2)', n; END IF;

    PERFORM set_config('app.current_role', 'CLERK', true);
    PERFORM set_config('app.user_role', 'CLERK', true);
    SELECT count(*) INTO n FROM advocate_replies;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: CLERK sees % replies', n; END IF;
    SELECT count(*) INTO n FROM whistleblower_redaction_terms;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: CLERK sees % redaction terms', n; END IF;
    RAISE NOTICE 'PASS: non-advocate roles keep complaint visibility; COUNSEL reads replies; CLERK reads none';
END $$;

-- 7. Even the table owner cannot rewrite a reply (trigger, not just grants).
RESET ROLE;
DO $$
BEGIN
    BEGIN
        UPDATE advocate_replies SET is_late = NOT is_late
        WHERE complaint_id = '00000000-0000-7000-8000-000000000c01';
        RAISE EXCEPTION 'FAIL: superuser updated an advocate reply';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: trg_immutable_advocate_replies blocks UPDATE even for the owner';
    END;
END $$;

ROLLBACK;

\echo 'PASS: slice 3b advocate reply suite completed (all fixtures rolled back)'
