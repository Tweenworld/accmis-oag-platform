-- Slice 1 database proofs (run against a database with migrations 001-007 applied).
\set ON_ERROR_STOP 1

BEGIN;
INSERT INTO kenya_counties (county_code, county_name, office_region_id)
VALUES (47, 'Nairobi (synthetic test)', 'NAIROBI_HQ')
ON CONFLICT (county_code) DO NOTHING;

INSERT INTO help_forms (help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code, submitted_by_sub)
VALUES
    ('00000000-0000-7000-8000-000000000101', 'WALK_IN', repeat('c', 64), ''::bytea, 'forged walk-in without sub', 47, NULL),
    ('00000000-0000-7000-8000-000000000102', 'WALK_IN', repeat('d', 64), ''::bytea, 'verified clerk walk-in', 47, 'clerk-sub-1')
ON CONFLICT DO NOTHING;

INSERT INTO complaints (complaint_id, acc_ref_number, help_form_id, incident_date, county_code)
VALUES ('00000000-0000-7000-8000-0000000001c1', 'ACC/2099/00101', '00000000-0000-7000-8000-000000000102', DATE '2026-01-01', 47)
ON CONFLICT DO NOTHING;
COMMIT;

SET ROLE accmis_app_user;

-- 1. Walk-in scorecard counts only WALK_IN rows with non-null submitted_by_sub.
DO $$
DECLARE
    walkins BIGINT;
    expected BIGINT;
BEGIN
    PERFORM accmis_refresh_quarterly_scorecard();
    SELECT count(*) INTO expected FROM help_forms WHERE NOT is_demo AND intake_channel = 'WALK_IN' AND submitted_by_sub IS NOT NULL;
    SELECT walkin_counter_logs INTO walkins FROM mv_quarterly_acc_scorecard;
    IF walkins <> expected THEN
        RAISE EXCEPTION 'FAIL: walkin_counter_logs=% <> expected=%', walkins, expected;
    END IF;
    RAISE NOTICE 'PASS: walkin_counter_logs ignores forged WALK_IN rows without submitted_by_sub (count=%)', walkins;
END $$;

-- 2. Section 53 service fields: deadline uses s53_response_days, trigger blocks direct updates,
--    and correction context allows supervisor update.
DO $$
DECLARE
    served TIMESTAMPTZ := TIMESTAMPTZ '2026-12-02 10:00:00+00';
    due TIMESTAMPTZ;
BEGIN
    UPDATE complaints
    SET s53_notice_served_at = served,
        s53_service_method = 'EMAIL',
        s53_service_proof_ref = 'msg-123',
        s53_service_recorded_by = 'counsel-sub-1',
        s53_service_recorded_at = NOW(),
        s53_response_days = 14
    WHERE complaint_id = '00000000-0000-7000-8000-0000000001c1'
      AND s53_notice_served_at IS NULL;

    SELECT s53_response_deadline_at INTO due
    FROM complaints WHERE complaint_id = '00000000-0000-7000-8000-0000000001c1';
    IF due <> served + INTERVAL '336 hours' THEN
        RAISE EXCEPTION 'FAIL: s53 deadline % <> served + 14*24h', due;
    END IF;

    BEGIN
        UPDATE complaints
        SET s53_service_proof_ref = 'tampered-ref'
        WHERE complaint_id = '00000000-0000-7000-8000-0000000001c1';
        RAISE EXCEPTION 'FAIL: direct update to s53_service_proof_ref succeeded';
    EXCEPTION WHEN insufficient_privilege THEN
        RAISE NOTICE 'PASS: trg_protect_s53_service_fields blocked direct update';
    END;

    PERFORM set_config('app.s53_service_correction', 'true', true);
    UPDATE complaints
    SET s53_service_proof_ref = 'corrected-ref'
    WHERE complaint_id = '00000000-0000-7000-8000-0000000001c1';
    PERFORM set_config('app.s53_service_correction', '', true);
    RAISE NOTICE 'PASS: s53 service correction succeeded under app.s53_service_correction=true';
END $$;

RESET ROLE;
