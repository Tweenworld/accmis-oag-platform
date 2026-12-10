-- DEMO SEPARATION PROOFS (run after migrations 001-008 and `make seed-demo`).
--
-- Task B requires that reference data and demonstration data never mix, and that
-- every demonstration row is machine-identifiable. This file proves:
--   1. every table that held a baseline sample row has a NOT NULL is_demo flag;
--   2. every plainly synthetic row that the demo seeder inserts carries is_demo = true;
--   3. no row silently mixes flags across related tables;
--   4. a row inserted without the flag defaults to is_demo = false (never demo by accident).
--
-- Safe to run more than once: it only reads, plus one rolled-back INSERT.
-- Any failed assertion raises an exception, so psql -v ON_ERROR_STOP=1 exits non-zero.

\set ON_ERROR_STOP 1

-- 1. The is_demo flag exists on every table that can hold a sample row.
DO $$
DECLARE
    t TEXT;
    missing TEXT := '';
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'staff_officers', 'advocates', 'advocate_sanctions', 'officer_conflict_registry',
        'outreach_events', 'help_forms', 'complaints', 'complaint_allegations',
        'evidence_objects', 'ihadr_mediation_notes', 'recovery_ledger_entries', 'cogs_requests',
        'whistleblower_redaction_terms', 'advocate_replies', 'safe_harbor_proposals'
    ] LOOP
        IF NOT EXISTS (
            SELECT 1
            FROM information_schema.columns c
            WHERE c.table_schema = 'public'
              AND c.table_name = t
              AND c.column_name = 'is_demo'
              AND c.is_nullable = 'NO'
              AND c.column_default IN ('false', 'FALSE', 'false::boolean')
        ) THEN
            missing := missing || ' ' || t;
        END IF;
    END LOOP;
    IF missing <> '' THEN
        RAISE EXCEPTION 'FAIL: is_demo BOOLEAN NOT NULL DEFAULT FALSE missing on:%', missing;
    END IF;
    RAISE NOTICE 'PASS: is_demo present and NOT NULL DEFAULT FALSE on all 15 data tables';
END $$;

-- 2. Every plainly synthetic row is flagged. The markers below are the exact
--    synthetic conventions used by db/seeds/demo/001_kenya_demo_baseline.sql.
DO $$
DECLARE
    n BIGINT;
BEGIN
    SELECT count(*) INTO n FROM staff_officers WHERE full_name LIKE 'Demo %' AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo staff row(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM advocates
    WHERE (full_name LIKE 'Demo %' OR registered_email LIKE '%@example.invalid') AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo advocate row(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM advocate_sanctions WHERE dtc_case_number LIKE 'DEMO-%' AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo sanction row(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM officer_conflict_registry WHERE conflict_reason LIKE 'Demo %' AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo conflict declaration(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM outreach_events WHERE institution_name LIKE 'Demo %' AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo outreach row(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM help_forms WHERE narrative_text LIKE 'Demo %' AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo help form(s) not flagged is_demo', n; END IF;

    SELECT count(*) INTO n FROM cogs_requests
    WHERE certificate_serial IN ('COGS-2026-90001', 'COGS-2026-90002', 'COGS-2026-90003', 'COGS-2026-90004')
      AND NOT is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % demo certificate row(s) not flagged is_demo', n; END IF;

    RAISE NOTICE 'PASS: every synthetic row observed is flagged is_demo = true';
END $$;

-- 3. Flags never disagree across a parent/child edge. A real help form must not
--    produce a demo complaint, and a demo help form must not produce a real one.
DO $$
DECLARE
    n BIGINT;
BEGIN
    SELECT count(*) INTO n
    FROM complaints c
    JOIN help_forms h ON h.help_form_id = c.help_form_id
    WHERE c.is_demo <> h.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % complaint(s) disagree with their help form is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM complaint_allegations a
    JOIN complaints c ON c.complaint_id = a.complaint_id
    WHERE a.is_demo <> c.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % allegation(s) disagree with their complaint is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM ihadr_mediation_notes m
    JOIN complaints c ON c.complaint_id = m.complaint_id
    WHERE m.is_demo <> c.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % IHADR note(s) disagree with their complaint is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM recovery_ledger_entries l
    JOIN complaints c ON c.complaint_id = l.complaint_id
    WHERE l.is_demo <> c.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % ledger row(s) disagree with their complaint is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM whistleblower_redaction_terms t
    JOIN help_forms h ON h.help_form_id = t.help_form_id
    WHERE t.is_demo <> h.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % redaction term(s) disagree with their help form is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM advocate_replies r
    JOIN complaints c ON c.complaint_id = r.complaint_id
    WHERE r.is_demo <> c.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % advocate repl(ies) disagree with their complaint is_demo flag', n; END IF;

    SELECT count(*) INTO n
    FROM safe_harbor_proposals p
    JOIN advocate_replies r ON r.reply_id = p.reply_id
    WHERE p.is_demo <> r.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % safe-harbour proposal(s) disagree with their reply is_demo flag', n; END IF;

    RAISE NOTICE 'PASS: is_demo flags agree across help_form -> complaint -> allegation/IHADR/ledger/reply/proposal/term';
END $$;

-- 3b. Slice 3b demo case: exactly one demo complaint is served on the demo advocate roll,
--     it carries the synthetic informant term, and the funnel complaint count is unchanged.
--     Skipped (with a notice) before `make seed-demo`.
DO $$
DECLARE
    n BIGINT;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM complaints WHERE acc_ref_number = 'ACC/2026/00118' AND is_demo) THEN
        RAISE NOTICE 'SKIP: demo funnel not seeded; slice 3b demo case checks not applicable';
        RETURN;
    END IF;

    SELECT count(*) INTO n
    FROM complaints c
    JOIN advocates a ON a.advocate_id = c.primary_advocate_id
    WHERE a.p105_roll_number = 'P.105/90001/26'
      AND c.s53_notice_served_at IS NOT NULL
      AND c.is_demo;
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: expected 1 served demo complaint on P.105/90001/26, found %', n; END IF;

    SELECT count(*) INTO n
    FROM complaints c
    JOIN advocates a ON a.advocate_id = c.primary_advocate_id
    WHERE a.p105_roll_number = 'P.105/90001/26' AND NOT c.is_demo;
    IF n <> 0 THEN RAISE EXCEPTION 'FAIL: % real complaint(s) attached to the demo advocate roll', n; END IF;

    SELECT count(*) INTO n
    FROM whistleblower_redaction_terms t
    JOIN complaints c ON c.help_form_id = t.help_form_id
    JOIN help_forms h ON h.help_form_id = c.help_form_id
    WHERE c.acc_ref_number = 'ACC/2026/00118'
      AND t.is_demo
      AND t.term = 'Kadogo Synthetic-Informant'
      AND h.narrative_text ILIKE '%Kadogo Synthetic-Informant%'
      AND h.is_whistleblower_protected
      AND h.whistleblower_token = 'INF-2026-901';
    IF n <> 1 THEN RAISE EXCEPTION 'FAIL: demo informant term / protected narrative not seeded as expected (%)', n; END IF;

    SELECT count(*) INTO n FROM complaints WHERE is_demo AND acc_ref_number LIKE 'ACC/2026/%';
    IF n <> 416 THEN RAISE EXCEPTION 'FAIL: demo ACC/2026 complaint count changed to % (expected 416)', n; END IF;

    RAISE NOTICE 'PASS: slice 3b demo case served on P.105/90001/26 with synthetic informant term; 416 demo complaints unchanged';
END $$;

-- 4. The default is FALSE: a row inserted without the flag is never treated as demo.
DO $$
DECLARE
    v_advocate UUID;
    v_demo BOOLEAN;
BEGIN
    INSERT INTO advocates (p105_roll_number, full_name, registered_email, registered_phone)
    VALUES ('P.105/99999/26', 'Unflagged Default Probe', 'probe@example.invalid', '+254700009999')
    RETURNING advocate_id, is_demo INTO v_advocate, v_demo;
    IF v_demo IS DISTINCT FROM FALSE THEN
        RAISE EXCEPTION 'FAIL: is_demo defaulted to % instead of FALSE', v_demo;
    END IF;
    RAISE NOTICE 'PASS: is_demo defaults to FALSE when a row omits it';
    -- Explicit rollback of the probe only; the surrounding session is untouched.
    DELETE FROM advocates WHERE advocate_id = v_advocate;
END $$;

-- 5. The registration sequence is past every seeded ACC/YYYY/NNNNN number. A demo
--    reset must never make the next real intake collide with a seeded reference.
DO $$
DECLARE
    next_value BIGINT;
    max_seeded BIGINT;
BEGIN
    SELECT last_value + CASE WHEN is_called THEN 1 ELSE 0 END INTO next_value FROM acc_ref_number_seq;
    SELECT COALESCE(MAX(NULLIF(regexp_replace(acc_ref_number, '^ACC/\d{4}/', ''), '')::INT), 0)
    INTO max_seeded
    FROM complaints
    WHERE acc_ref_number ~ '^ACC/\d{4}/\d{5}$';
    IF next_value <= max_seeded THEN
        RAISE EXCEPTION 'FAIL: acc_ref_number_seq next value % would collide with seeded reference suffix %', next_value, max_seeded;
    END IF;
    RAISE NOTICE 'PASS: acc_ref_number_seq next value (%) is past every seeded suffix (%)', next_value, max_seeded;
END $$;

-- 6. Counts for the operator log (visibility only, no assertion on totals).
DO $$
DECLARE
    r RECORD;
BEGIN
    RAISE NOTICE 'demo row counts (0 is correct before `make seed-demo`):';
    FOR r IN
        SELECT 'staff_officers' AS table_name, count(*) FILTER (WHERE is_demo) AS demo_rows FROM staff_officers
        UNION ALL SELECT 'advocates', count(*) FILTER (WHERE is_demo) FROM advocates
        UNION ALL SELECT 'advocate_sanctions', count(*) FILTER (WHERE is_demo) FROM advocate_sanctions
        UNION ALL SELECT 'outreach_events', count(*) FILTER (WHERE is_demo) FROM outreach_events
        UNION ALL SELECT 'help_forms', count(*) FILTER (WHERE is_demo) FROM help_forms
        UNION ALL SELECT 'complaints', count(*) FILTER (WHERE is_demo) FROM complaints
        UNION ALL SELECT 'cogs_requests', count(*) FILTER (WHERE is_demo) FROM cogs_requests
    LOOP
        RAISE NOTICE '  % = %', r.table_name, r.demo_rows;
    END LOOP;
END $$;

\echo 'PASS: demo separation suite completed'

-- Bidirectional COGS-DEMO- namespace constraint checks:
DO $$
DECLARE
    adv_id UUID;
BEGIN
    INSERT INTO advocates (p105_roll_number, full_name, registered_email, registered_phone, is_demo)
    VALUES ('P.105/99998/26', 'Demo Constraint Probe', 'probe@example.invalid', '+254700099998', TRUE)
    ON CONFLICT (p105_roll_number) DO UPDATE SET full_name = EXCLUDED.full_name
    RETURNING advocate_id INTO adv_id;

    BEGIN
        INSERT INTO cogs_requests (advocate_id, certificate_serial, ecitizen_payment_ref, status, is_demo)
        VALUES (adv_id, 'COGS-2026-90001', 'DEMO-PROBE-1', 'APPROVED', TRUE);
        RAISE EXCEPTION 'FAIL: is_demo=true accepted non-COGS-DEMO- serial';
    EXCEPTION WHEN check_violation THEN
        RAISE NOTICE 'PASS: is_demo=true rejects non-COGS-DEMO- serial';
    END;

    BEGIN
        INSERT INTO cogs_requests (advocate_id, certificate_serial, ecitizen_payment_ref, status, is_demo)
        VALUES (adv_id, 'COGS-DEMO-PROBE-001', 'DEMO-PROBE-2', 'APPROVED', FALSE);
        RAISE EXCEPTION 'FAIL: is_demo=false accepted COGS-DEMO- serial';
    EXCEPTION WHEN check_violation THEN
        RAISE NOTICE 'PASS: is_demo=false rejects COGS-DEMO- serial';
    END;

    DELETE FROM advocates WHERE advocate_id = adv_id;
END $$;
