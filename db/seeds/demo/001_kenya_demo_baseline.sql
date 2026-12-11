-- ACCMIS DEMO-ONLY DATA (Q1 FY 2026/27 demonstration baseline)
--
-- Loaded ONLY by `make seed-demo`, which refuses to run unless DEMO_MODE=true and
-- ENV != production. Nothing here may be moved into db/migrations or db/seed.
--
-- Every row is marked is_demo = TRUE. Names, firms, roll numbers, DTC numbers,
-- serials, emails and phone numbers are plainly synthetic. The four CoGS rows at
-- the top of section 6 exist for the public verifier:
--   COGS-DEMO-VALID-001       signed valid       (signature/token written by cmd/demoseed)
--   COGS-DEMO-EXPIRED-001     expired            (unsigned; register status only)
--   COGS-DEMO-SANCTIONED-001  sanctioned         (unsigned; active demo sanction)
--   COGS-DEMO-UNSIGNED-001    unsigned, in date  (not_checked; register status only)
-- `COGS-DEMO-VALID-001` from the task prompt is rejected by the
-- cogs_requests_certificate_serial_check regex (^COGS-\d{4}-\d{5}$); the validator
-- was intentionally not loosened.
--
-- Idempotent: re-running creates nothing new and reports no error.

BEGIN;

-- =============================================================================
-- 1. DEMO STAFF PERSONAS (Keycloak subs match infra/keycloak/realm-accmis.json)
-- =============================================================================
INSERT INTO staff_officers (
    officer_id, keycloak_sub, staff_number, full_name, role_code, office_region_id,
    active_trauma_cases_count, max_trauma_cap, is_demo
) VALUES
    ('11111111-1111-7111-8111-000000000001', '11111111-1111-7111-8111-000000000001', 'DEMO-CLK-001', 'Demo Clerk Nairobi',      'CLERK',        'NAIROBI_HQ', 0, 5, TRUE),
    ('11111111-1111-7111-8111-000000000002', '11111111-1111-7111-8111-000000000002', 'DEMO-SC-014',  'Demo Counsel Nairobi',    'COUNSEL',      'NAIROBI_HQ', 2, 5, TRUE),
    ('11111111-1111-7111-8111-000000000003', 'sub-counsel-mombasa',                  'DEMO-SC-022',  'Demo Counsel Mombasa',    'COUNSEL',      'MOMBASA_REG', 1, 5, TRUE),
    ('11111111-1111-7111-8111-000000000004', 'sub-prosecutor-wanjiku',               'DEMO-PR-007',  'Demo Prosecutor',         'PROSECUTOR',   'NAIROBI_HQ', 3, 5, TRUE),
    ('11111111-1111-7111-8111-000000000005', '11111111-1111-7111-8111-000000000005', 'DEMO-MD-003',  'Demo Mediator',           'MEDIATOR',     'NAIROBI_HQ', 2, 5, TRUE),
    ('11111111-1111-7111-8111-000000000006', '11111111-1111-7111-8111-000000000006', 'DEMO-SUP-002', 'Demo Supervisor',         'SUPERVISOR',   'NAIROBI_HQ', 1, 5, TRUE),
    ('11111111-1111-7111-8111-000000000007', 'sub-comm-chair',                       'DEMO-COM-001', 'Demo Commissioner',       'COMMISSIONER', 'NAIROBI_HQ', 0, 5, TRUE),
    ('11111111-1111-7111-8111-000000000008', 'sub-auditor-oag',                      'DEMO-AUD-001', 'Demo Auditor',            'AUDITOR',      'NAIROBI_HQ', 0, 5, TRUE)
ON CONFLICT (officer_id) DO UPDATE
    SET keycloak_sub = EXCLUDED.keycloak_sub
    WHERE staff_officers.is_demo = TRUE;

-- =============================================================================
-- 2. DEMO ADVOCATES (synthetic names/firms; P.105 roll format is still enforced)
-- =============================================================================
INSERT INTO advocates (
    advocate_id, p105_roll_number, full_name, law_firm_reg_no, law_firm_name,
    office_town, office_building, county_code, registered_email, registered_phone,
    lsk_practising_status, is_vip_public_figure, is_demo
) VALUES
    ('22222222-2222-7222-8222-000000000001', 'P.105/90001/26', 'Demo Advocate Valid',      'DEMO-LF-001', 'Demo Chambers',        'Nairobi', 'Demo Building, 1st Floor', 47, 'demo.valid@example.invalid',      '+254700000001', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000002', 'P.105/90002/26', 'Demo Advocate Expired',    'DEMO-LF-002', 'Demo Chambers Two',    'Nairobi', 'Demo Building, 2nd Floor', 47, 'demo.expired@example.invalid',    '+254700000002', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000003', 'P.105/90003/26', 'Demo Advocate Sanctioned', 'DEMO-LF-003', 'Demo Sanction Chambers','Nairobi', 'Demo Building, 3rd Floor', 47, 'demo.sanctioned@example.invalid', '+254700000003', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000004', 'P.105/90004/26', 'Demo Advocate Unsigned',   'DEMO-LF-004', 'Demo Unsigned Chambers','Kisumu',  'Demo Building, 4th Floor', 42, 'demo.unsigned@example.invalid',   '+254700000004', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000005', 'P.105/90005/26', 'Demo Advocate Funnel One', 'DEMO-LF-005', 'Demo Funnel Chambers',  'Nairobi', 'Demo Building, 5th Floor', 47, 'demo.funnel1@example.invalid',    '+254700000005', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000006', 'P.105/90006/26', 'Demo Advocate Funnel Two', 'DEMO-LF-006', 'Demo Funnel Chambers Two','Mombasa','Demo Building, 6th Floor', 1,  'demo.funnel2@example.invalid',    '+254700000006', 'ACTIVE',    FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000007', 'P.105/90007/26', 'Demo Senior Counsel VIP',  'DEMO-LF-007', 'Demo VIP Chambers',    'Nairobi', 'Demo Building, 7th Floor', 47, 'demo.vip@example.invalid',        '+254700000007', 'ACTIVE',     TRUE,  TRUE),
    ('22222222-2222-7222-8222-000000000008', 'P.105/90008/26', 'Demo Advocate Suspended Three', 'DEMO-LF-008', 'Demo Suspended Chambers', 'Nakuru', 'Demo Building, 8th Floor', 32, 'demo.suspended3@example.invalid', '+254700000008', 'SUSPENDED', FALSE, TRUE),
    ('22222222-2222-7222-8222-000000000009', 'P.105/90009/26', 'Demo Advocate Struck Off', 'DEMO-LF-009', 'Demo Struck Chambers',  'Eldoret', 'Demo Building, 9th Floor', 27, 'demo.struckoff@example.invalid',  '+254700000009', 'STRUCK_OFF', FALSE, TRUE)
ON CONFLICT (advocate_id) DO NOTHING;

-- Conflict-of-interest declaration for the supervisor (R31 demo only).
INSERT INTO officer_conflict_registry (officer_id, law_firm_reg_no, conflict_reason, is_demo)
SELECT '11111111-1111-7111-8111-000000000006', 'DEMO-LF-005', 'Demo conflict: former pupil-master relationship (synthetic)', TRUE
WHERE NOT EXISTS (
    SELECT 1 FROM officer_conflict_registry
    WHERE officer_id = '11111111-1111-7111-8111-000000000006' AND law_firm_reg_no = 'DEMO-LF-005'
);

-- Demo enforced sanctions: used by the sanctioned certificate and the KPI count.
INSERT INTO advocate_sanctions (
    advocate_id, dtc_case_number, sanction_type, effective_from, effective_until,
    gazette_notice_ref, is_demo
) VALUES
    ('22222222-2222-7222-8222-000000000003', 'DEMO-DTC-001', 'SUSPENSION',  DATE '2026-07-27', DATE '2029-07-26', 'DEMO-GN-001', TRUE),
    ('22222222-2222-7222-8222-000000000006', 'DEMO-DTC-002', 'SUSPENSION',  DATE '2026-06-01', DATE '2029-06-01', 'DEMO-GN-002', TRUE),
    ('22222222-2222-7222-8222-000000000008', 'DEMO-DTC-003', 'SUSPENSION',  DATE '2026-08-14', DATE '2028-08-13', 'DEMO-GN-003', TRUE),
    ('22222222-2222-7222-8222-000000000009', 'DEMO-DTC-004', 'STRIKE_OFF',  DATE '2026-09-21', NULL,              'DEMO-GN-004', TRUE)
ON CONFLICT (dtc_case_number) DO NOTHING;

-- =============================================================================
-- 3. DEMO OUTREACH KPI ROWS (2 events, 1,330 attendees)
-- =============================================================================
INSERT INTO outreach_events (institution_name, event_date, topic, attendee_count, is_demo)
SELECT v.institution_name, v.event_date, v.topic, v.attendee_count, TRUE
FROM (VALUES
    ('Demo School of Law (Karen Campus)',  '2026-08-19'::date, 'Demo: advocates practice ethics and fiduciary duties', 840),
    ('Demo University Faculty of Law',     '2026-09-11'::date, 'Demo: preventing professional misconduct and ADR', 490)
) AS v(institution_name, event_date, topic, attendee_count)
WHERE NOT EXISTS (SELECT 1 FROM outreach_events WHERE is_demo);

-- =============================================================================
-- 4. DEMO REGISTER STATUS CASES FOR THE PUBLIC VERIFIER
--    4 signed/unsigned rows on top of 101 funnel CoGS rows keeps the demo KPI at
--    105 received / 97 approved / 8 denied.
-- =============================================================================
INSERT INTO cogs_requests (
    advocate_id, certificate_serial, ecitizen_payment_ref, ifmis_reconciled_at,
    status, decided_by_counsel_id, issued_at, expires_at, is_demo
)
SELECT
    a.advocate_id,
    v.serial,
    v.pay_ref,
    NOW() - INTERVAL '1 day',
    'APPROVED',
    '11111111-1111-7111-8111-000000000002',
    NOW() - INTERVAL '1 day',
    v.expires_at,
    TRUE
FROM (VALUES
    ('P.105/90001/26', 'COGS-DEMO-VALID-001',      'DEMO-ECIT-PAY-90001', (NOW() + INTERVAL '88 days')::timestamptz),
    ('P.105/90002/26', 'COGS-DEMO-EXPIRED-001',    'DEMO-ECIT-PAY-90002', (NOW() - INTERVAL '10 days')::timestamptz),
    ('P.105/90003/26', 'COGS-DEMO-SANCTIONED-001', 'DEMO-ECIT-PAY-90003', (NOW() + INTERVAL '88 days')::timestamptz),
    ('P.105/90004/26', 'COGS-DEMO-UNSIGNED-001',   'DEMO-ECIT-PAY-90004', (NOW() + INTERVAL '88 days')::timestamptz)
) AS v(roll_number, serial, pay_ref, expires_at)
JOIN advocates a ON a.p105_roll_number = v.roll_number
ON CONFLICT (certificate_serial) DO NOTHING;

-- =============================================================================
-- 5. DEMO KPI FUNNEL: walk-ins, complaints, IHADR, allegations, recovery, CoGS
--    Generates 1,243 WALK_IN help forms (416 converted), 3,087 legacy files and
--    101 funnel CoGS requests (93 approved + 8 denied).
-- =============================================================================
DO $$
DECLARE
    i INT;
    v_hf_id UUID;
    v_comp_id UUID;
    v_state VARCHAR(32);
    v_county INT;
    v_region VARCHAR(32);
    v_soppec VARCHAR(36);
    v_adv_id UUID;
    v_channel VARCHAR(24);
BEGIN
    IF EXISTS (SELECT 1 FROM complaints WHERE acc_ref_number = 'ACC/2026/00001') THEN
        RETURN;
    END IF;

    -- Part A: 1,243 walk-in counter logs; the first 416 become Q1 registered complaints.
    FOR i IN 1..1243 LOOP
        v_hf_id := uuidv7();
        v_county := CASE
            WHEN i % 100 = 0 THEN 5  -- Lamu: a sub-k=5 cell to exercise suppression
            WHEN i % 4 = 0 THEN 47
            WHEN i % 4 = 1 THEN 1
            WHEN i % 4 = 2 THEN 42
            ELSE 32
        END;
        SELECT office_region_id INTO v_region FROM kenya_counties WHERE county_code = v_county;

        INSERT INTO help_forms (
            help_form_id, intake_channel, office_region_id, county_code,
            complainant_id_hash, complainant_pii_enc, narrative_text,
            citizen_readback_confirmed_at, converted_to_complaint, submitted_by_sub, is_demo
        ) VALUES (
            v_hf_id, 'WALK_IN', v_region, v_county,
            encode(sha256(('DEMO-NID-WALKIN-' || i)::bytea), 'hex'),
            '\xdeadbeef'::bytea,
            'Demo walk-in inquiry/complaint #' || i || ' regarding a synthetic advocate transaction.',
            NOW() - INTERVAL '30 days',
            (i <= 416),
            'sub-clerk-nairobi',
            TRUE
        );

        IF i <= 416 THEN
            v_comp_id := uuidv7();
            v_adv_id := CASE WHEN i % 2 = 0
                THEN '22222222-2222-7222-8222-000000000005'::uuid
                ELSE '22222222-2222-7222-8222-000000000006'::uuid END;

            IF i BETWEEN 1 AND 21 THEN
                v_state := 'CLOSED_RECONCILED';
            ELSIF i BETWEEN 22 AND 58 THEN
                v_state := 'DT_SETTLED';
            ELSIF i BETWEEN 59 AND 64 THEN
                v_state := 'DT_CONVICTED';
            ELSIF i BETWEEN 65 AND 69 THEN
                v_state := 'DT_WITHDRAWN';
            ELSIF i = 70 THEN
                v_state := 'DT_ABATED';
            ELSIF i BETWEEN 71 AND 117 THEN
                v_state := 'TRIBUNAL_PROSECUTION';
            ELSE
                v_state := 'PRELIMINARY_INQUIRY';
            END IF;

            INSERT INTO complaints (
                complaint_id, acc_ref_number, help_form_id, primary_advocate_id,
                assigned_counsel_id, coi_attestation_signed_at, office_region_id, county_code,
                current_state, incident_date, complainant_csat_score, is_demo
            ) VALUES (
                v_comp_id,
                'ACC/2026/' || LPAD(i::text, 5, '0'),
                v_hf_id,
                v_adv_id,
                '11111111-1111-7111-8111-000000000002',
                NOW() - INTERVAL '25 days',
                v_region,
                v_county,
                v_state,
                CURRENT_DATE - INTERVAL '180 days',
                CASE WHEN v_state LIKE 'CLOSED%' OR v_state LIKE 'DT_%' THEN 5 ELSE NULL END,
                TRUE
            );

            IF i BETWEEN 1 AND 79 THEN
                INSERT INTO ihadr_mediation_notes (
                    complaint_id, mediator_officer_id, without_prejudice_notes_enc,
                    session_outcome, is_demo
                ) VALUES (
                    v_comp_id,
                    '11111111-1111-7111-8111-000000000005',
                    '\xcafebabe'::bytea,
                    CASE WHEN i <= 21 THEN 'SETTLED' ELSE 'IMPASSE' END,
                    TRUE
                );
            END IF;

            v_soppec := CASE
                WHEN i % 100 < 48 THEN 'WITHHOLDING_FUNDS'
                WHEN i % 100 < 66 THEN 'FAILURE_TO_ACCOUNT'
                WHEN i % 100 < 83 THEN 'FAILURE_RENDER_SERVICES'
                WHEN i % 100 < 90 THEN 'FAILURE_INFORM_CLIENTS'
                WHEN i % 100 < 94 THEN 'LACK_OF_INTEGRITY'
                WHEN i % 100 < 97 THEN 'OVERCHARGING'
                WHEN i % 100 = 97 THEN 'WITHOUT_INSTRUCTIONS'
                WHEN i % 100 = 98 THEN 'WITHHOLDING_DOCUMENTS'
                ELSE 'BREACH_UNDERTAKING'
            END;

            INSERT INTO complaint_allegations (
                complaint_id, count_number, soppec_code, claimed_amount, is_demo
            ) VALUES (v_comp_id, 1, v_soppec, 150000.00, TRUE);
        END IF;
    END LOOP;

    -- Part B: 3,087 legacy running files.
    FOR i IN 1..3087 LOOP
        v_hf_id := uuidv7();
        v_comp_id := uuidv7();
        v_channel := CASE WHEN i % 2 = 0 THEN 'ECITIZEN' ELSE 'EMAIL' END;

        INSERT INTO help_forms (
            help_form_id, intake_channel, office_region_id, county_code,
            complainant_id_hash, complainant_pii_enc, narrative_text,
            converted_to_complaint, is_demo
        ) VALUES (
            v_hf_id, v_channel, 'NAIROBI_HQ', 47,
            encode(sha256(('DEMO-NID-LEGACY-' || i)::bytea), 'hex'),
            '\xdeadbeef'::bytea,
            'Demo legacy running file record #' || i,
            TRUE,
            TRUE
        );

        INSERT INTO complaints (
            complaint_id, acc_ref_number, help_form_id, primary_advocate_id,
            assigned_counsel_id, office_region_id, county_code,
            current_state, incident_date, legacy_qr_barcode, is_demo
        ) VALUES (
            v_comp_id,
            'ACC/2025/' || LPAD(i::text, 5, '0'),
            v_hf_id,
            '22222222-2222-7222-8222-000000000005',
            '11111111-1111-7111-8111-000000000002',
            'NAIROBI_HQ',
            47,
            'LEGACY_STAGED',
            CURRENT_DATE - INTERVAL '400 days',
            'ACC-LEG-2025-' || LPAD(i::text, 5, '0'),
            TRUE
        );
    END LOOP;

    -- Part C: exact cent-precision demo recovery pool (KES 24,794,270.00).
    INSERT INTO recovery_ledger_entries (
        complaint_id, entry_type, original_currency, original_amount, cbk_exchange_rate,
        external_tx_ref, complainant_confirmed_at, recorded_by_sub, is_demo
    )
    SELECT
        complaint_id, 'INSTALLMENT_VERIFIED', 'KES', 24794270.00, 1.000000,
        'DEMO-Q1-FY2627-VERIFIED-POOL', NOW() - INTERVAL '5 days', 'sub-mediator-otieno', TRUE
    FROM complaints WHERE acc_ref_number = 'ACC/2026/00001';

    -- Part D: 101 funnel CoGS requests (93 approved + 8 denied); section 4 adds 4.
    FOR i IN 1..101 LOOP
        INSERT INTO cogs_requests (
            advocate_id, certificate_serial, ecitizen_payment_ref,
            ifmis_reconciled_at, status, denial_reason_code, decided_by_counsel_id,
            issued_at, expires_at, is_demo
        ) VALUES (
            CASE WHEN i <= 93
                THEN '22222222-2222-7222-8222-000000000005'::uuid
                ELSE '22222222-2222-7222-8222-000000000001'::uuid END,
            CASE WHEN i <= 93
                THEN 'COGS-DEMO-FUNNEL-' || LPAD(i::text, 5, '0')
                ELSE NULL END,
            'DEMO-ECIT-PAY-2026-' || LPAD(i::text, 6, '0'),
            NOW() - INTERVAL '2 days',
            CASE WHEN i <= 93 THEN 'APPROVED' ELSE 'DENIED' END,
            CASE WHEN i > 93 THEN 'ACTIVE_DT_SANCTION' ELSE NULL END,
            '11111111-1111-7111-8111-000000000002',
            CASE WHEN i <= 93 THEN NOW() - INTERVAL '2 days' ELSE NULL END,
            CASE WHEN i <= 93 THEN NOW() + INTERVAL '88 days' ELSE NULL END,
            TRUE
        );
    END LOOP;
END
$$;

-- =============================================================================
-- 5b. SLICE 3B: ONE COMPLAINT SERVED ON THE DEMO ADVOCATE (P.105/90001/26)
--     Reuses funnel complaint ACC/2026/00118 (PRELIMINARY_INQUIRY) so every demo KPI
--     count stays exactly as above; only its respondent changes from 90005 to 90001.
--     The narrative carries a plainly synthetic informant term that must be redacted
--     before an advocate sees it. Service is recorded with the same column update and
--     deadline trigger as RecordSection53ServiceDetails (db/queries/e2e_wiring.sql);
--     the seed cannot write the Go-hashed audit-chain entry that the API path adds.
--     Every statement is guarded so a re-run changes nothing.
-- =============================================================================
UPDATE help_forms hf
SET is_whistleblower_protected = TRUE,
    whistleblower_token = 'INF-2026-901',
    narrative_text = 'Demo complaint (synthetic). The advocate received KES 150,000.00 for a land '
        || 'transfer and has not accounted for it. Our neighbour Mzee Kadogo Synthetic-Informant '
        || 'saw the cheque being banked and told us about it.'
FROM complaints c
WHERE c.help_form_id = hf.help_form_id
  AND c.acc_ref_number = 'ACC/2026/00118'
  AND c.is_demo
  AND hf.is_demo
  AND hf.whistleblower_token IS NULL;

INSERT INTO whistleblower_redaction_terms (help_form_id, term, created_by_sub, is_demo)
SELECT c.help_form_id, 'Kadogo Synthetic-Informant', 'sub-counsel-kamau', TRUE
FROM complaints c
WHERE c.acc_ref_number = 'ACC/2026/00118' AND c.is_demo
ON CONFLICT (help_form_id, term) DO NOTHING;

UPDATE complaints
SET primary_advocate_id = '22222222-2222-7222-8222-000000000001',
    updated_at = NOW()
WHERE acc_ref_number = 'ACC/2026/00118'
  AND is_demo
  AND primary_advocate_id = '22222222-2222-7222-8222-000000000005';

UPDATE complaints
SET s53_notice_served_at = NOW() - INTERVAL '2 days',
    s53_service_method = 'EMAIL',
    s53_service_proof_ref = 'DEMO-S53-SERVICE-ACC-2026-00118',
    s53_service_recorded_by = 'sub-counsel-kamau',
    s53_service_recorded_at = NOW(),
    s53_response_days = COALESCE((
        SELECT (rule_value->>'days')::int FROM statutory_rules_bitemporal
        WHERE rule_code = 'S53_RESPONSE_WINDOW_DAYS' AND valid_period @> CURRENT_DATE
        LIMIT 1
    ), 14),
    updated_at = NOW()
WHERE acc_ref_number = 'ACC/2026/00118'
  AND is_demo
  AND primary_advocate_id = '22222222-2222-7222-8222-000000000001'
  AND s53_notice_served_at IS NULL;

-- =============================================================================
-- 5c. SLICE 3C: DEMO IHADR_ACTIVE + RESTRICTED_ETHICAL_WALL CASES
-- =============================================================================
INSERT INTO help_forms (
    help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc,
    narrative_text, narrative_language, county_code, is_demo
) VALUES
    (
        '33333333-3333-7333-8333-000000000101',
        'PUBLIC_WEB',
        encode(sha256('DEMO-IHADR-3501'::bytea), 'hex'),
        '\x00'::bytea,
        'Demo IHADR active mediation matter (synthetic).',
        'en',
        47,
        TRUE
    ),
    (
        '33333333-3333-7333-8333-000000000102',
        'PUBLIC_WEB',
        encode(sha256('DEMO-VIP-WALL-3502'::bytea), 'hex'),
        '\x00'::bytea,
        'Demo VIP ethical-wall matter (synthetic).',
        'en',
        47,
        TRUE
    )
ON CONFLICT (help_form_id) DO NOTHING;

INSERT INTO complaints (
    complaint_id, acc_ref_number, help_form_id, primary_advocate_id,
    assigned_counsel_id, coi_attestation_signed_at, office_region_id, county_code,
    current_state, security_tier, ethical_wall_panel_subs, incident_date, is_demo
) VALUES
    (
        '33333333-3333-7333-8333-000000000001',
        'ACC/2026/03501',
        '33333333-3333-7333-8333-000000000101',
        '22222222-2222-7222-8222-000000000001',
        '11111111-1111-7111-8111-000000000002',
        NOW() - INTERVAL '5 days',
        'NAIROBI_HQ',
        47,
        'IHADR_ACTIVE',
        'STANDARD',
        '{}',
        CURRENT_DATE - INTERVAL '90 days',
        TRUE
    ),
    (
        '33333333-3333-7333-8333-000000000002',
        'ACC/2026/03502',
        '33333333-3333-7333-8333-000000000102',
        '22222222-2222-7222-8222-000000000007',
        '11111111-1111-7111-8111-000000000006',
        NOW() - INTERVAL '5 days',
        'NAIROBI_HQ',
        47,
        'IHADR_ACTIVE',
        'RESTRICTED_ETHICAL_WALL',
        ARRAY['11111111-1111-7111-8111-000000000006'],
        CURRENT_DATE - INTERVAL '90 days',
        TRUE
    )
ON CONFLICT (complaint_id) DO NOTHING;

-- =============================================================================
-- 6. ALIGN THE REGISTRATION SEQUENCE PAST THE FIXED DEMO NUMBERS
--    The funnel above writes ACC/YYYY/NNNNN directly (it is reproducing existing
--    registers), so the sequence must be advanced or the next real intake would
--    reuse a seeded number. This mirrors 007_slice1_hardening.sql and is safe to
--    re-run: GREATEST() never moves the sequence backwards.
-- =============================================================================
SELECT setval(
    'acc_ref_number_seq',
    GREATEST(
        (SELECT last_value FROM acc_ref_number_seq),
        COALESCE((
            SELECT MAX(NULLIF(regexp_replace(acc_ref_number, '^ACC/\d{4}/', ''), '')::INT)
            FROM complaints
            WHERE acc_ref_number ~ '^ACC/\d{4}/\d{5}$'
        ), 0)
    ),
    TRUE
);

-- =============================================================================
-- 7. REFRESH THE SCORECARD SO THE DEMO KPIs ARE IMMEDIATELY VISIBLE
-- =============================================================================
REFRESH MATERIALIZED VIEW mv_quarterly_acc_scorecard;

COMMIT;
