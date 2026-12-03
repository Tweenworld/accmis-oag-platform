-- ACCMIS KENYAN BASELINE DATA — Q1 FY 2026/27 

BEGIN;

-- 1. ALL 47 KENYAN COUNTIES MAPPED TO THE 8 SOVEREIGN OAG REGIONAL OFFICES 
INSERT INTO kenya_counties (county_code, county_name, office_region_id) VALUES
    (1,  'Mombasa',          'MOMBASA_REG'),
    (2,  'Kwale',            'MOMBASA_REG'),
    (3,  'Kilifi',           'MOMBASA_REG'),
    (4,  'Tana River',       'MOMBASA_REG'),
    (5,  'Lamu',             'MOMBASA_REG'),
    (6,  'Taita-Taveta',     'MOMBASA_REG'),
    (7,  'Garissa',          'GARISSA_REG'),
    (8,  'Wajir',            'GARISSA_REG'),
    (9,  'Mandera',          'GARISSA_REG'),
    (10, 'Marsabit',         'MERU_REG'),
    (11, 'Isiolo',           'MERU_REG'),
    (12, 'Meru',             'MERU_REG'),
    (13, 'Tharaka-Nithi',    'MERU_REG'),
    (14, 'Embu',             'MERU_REG'),
    (15, 'Kitui',            'NAIROBI_HQ'),
    (16, 'Machakos',         'NAIROBI_HQ'),
    (17, 'Makueni',          'NAIROBI_HQ'),
    (18, 'Nyandarua',        'NYERI_REG'),
    (19, 'Nyeri',            'NYERI_REG'),
    (20, 'Kirinyaga',        'NYERI_REG'),
    (21, 'Murang''a',        'NYERI_REG'),
    (22, 'Kiambu',           'NAIROBI_HQ'),
    (23, 'Turkana',          'ELDORET_REG'),
    (24, 'West Pokot',       'ELDORET_REG'),
    (25, 'Samburu',          'MERU_REG'),
    (26, 'Trans-Nzoia',      'ELDORET_REG'),
    (27, 'Uasin Gishu',      'ELDORET_REG'),
    (28, 'Elgeyo-Marakwet',  'ELDORET_REG'),
    (29, 'Nandi',            'ELDORET_REG'),
    (30, 'Baringo',          'NAKURU_REG'),
    (31, 'Laikipia',         'NAKURU_REG'),
    (32, 'Nakuru',           'NAKURU_REG'),
    (33, 'Narok',            'NAKURU_REG'),
    (34, 'Kajiado',          'NAIROBI_HQ'),
    (35, 'Kericho',          'NAKURU_REG'),
    (36, 'Bomet',            'NAKURU_REG'),
    (37, 'Kakamega',         'ELDORET_REG'),
    (38, 'Vihiga',           'ELDORET_REG'),
    (39, 'Bungoma',          'ELDORET_REG'),
    (40, 'Busia',            'ELDORET_REG'),
    (41, 'Siaya',            'KISUMU_REG'),
    (42, 'Kisumu',           'KISUMU_REG'),
    (43, 'Homa Bay',         'KISUMU_REG'),
    (44, 'Migori',           'KISUMU_REG'),
    (45, 'Kisii',            'KISUMU_REG'),
    (46, 'Nyamira',          'KISUMU_REG'),
    (47, 'Nairobi City',     'NAIROBI_HQ')
ON CONFLICT (county_code) DO NOTHING;

-- 2. BITEMPORAL STATUTORY & CONSTITUTIONAL RULES — ART. 50(2)(n)
INSERT INTO statutory_rules_bitemporal (rule_code, valid_period, rule_value, gazette_citation, approved_by_sub) VALUES
    ('S53_RESPONSE_WINDOW_DAYS', '[2015-01-01,)', '{"days": 14, "auto_append_soppec": "NO_ACC_RESPONSE"}'::jsonb, 'Advocates Act Cap 16 s.53', 'commissioner_chair'),
    ('LIMITATION_PERIOD_YEARS',  '[2015-01-01,)', '{"years": 6, "fraud_concealment_exception": true}'::jsonb, 'Limitation of Actions Act Cap 22 s.4 & s.26', 'commissioner_chair'),
    ('COMMISSION_QUORUM_MIN',    '[2015-01-01,)', '{"min_commissioners": 3}'::jsonb, 'Advocates Act Cap 16 s.53(2)', 'commissioner_chair'),
    ('DT_MAX_FINE_KES',          '[2015-01-01, 2024-07-01)', '{"max_fine_kes": "1000000.00"}'::jsonb, 'Statute Law (Misc. Amendments) Act 2014', 'commissioner_chair'),
    ('DT_MAX_FINE_KES',          '[2024-07-01,)', '{"max_fine_kes": "5000000.00"}'::jsonb, 'Legal Notice No. 112 of 2024', 'commissioner_chair'),
    ('COGS_APPLICATION_FEE_KES', '[2020-01-01,)', '{"fee_kes": "1000.00", "validity_days": 90}'::jsonb, 'OAG Treasury Fee Schedule 2020', 'commissioner_chair')
ON CONFLICT DO NOTHING;

-- 3. STAFF OFFICERS ACROSS ROLES & REGIONAL OFFICES 
INSERT INTO staff_officers (officer_id, keycloak_sub, staff_number, full_name, role_code, office_region_id, active_trauma_cases_count, max_trauma_cap) VALUES
    ('11111111-1111-7111-8111-000000000001', 'sub-clerk-nairobi',     'OAG-CLK-001', 'Grace Njeri Mwangi',      'CLERK',        'NAIROBI_HQ',  0, 5),
    ('11111111-1111-7111-8111-000000000002', 'sub-counsel-kamau',     'OAG-SC-014',  'David Kamau Njoroge',     'COUNSEL',      'NAIROBI_HQ',  2, 5),
    ('11111111-1111-7111-8111-000000000003', 'sub-counsel-mombasa',   'OAG-SC-022',  'Amina Hassan Salim',      'COUNSEL',      'MOMBASA_REG', 1, 5),
    ('11111111-1111-7111-8111-000000000004', 'sub-prosecutor-wanjiku','OAG-PR-007',  'Faith Wanjiku Kariuki',   'PROSECUTOR',   'NAIROBI_HQ',  3, 5),
    ('11111111-1111-7111-8111-000000000005', 'sub-mediator-otieno',   'OAG-MD-003',  'Peter Otieno Odhiambo',   'MEDIATOR',     'NAIROBI_HQ',  2, 5),
    ('11111111-1111-7111-8111-000000000006', 'sub-supervisor-mutua',  'OAG-SUP-002', 'Samuel Mutua Musyoka',    'SUPERVISOR',   'NAIROBI_HQ',  1, 5),
    ('11111111-1111-7111-8111-000000000007', 'sub-comm-chair',        'OAG-COM-001', 'Hon. Beatrice Chepkoech', 'COMMISSIONER', 'NAIROBI_HQ',  0, 5),
    ('11111111-1111-7111-8111-000000000008', 'sub-auditor-oag',       'OAG-AUD-001', 'Kenneth Kiprop Rotich',   'AUDITOR',      'NAIROBI_HQ',  0, 5)
ON CONFLICT (officer_id) DO NOTHING;

-- 4. ADVOCATES ROLL & DISCIPLINARY TRIBUNAL SANCTIONS (DTC 134/19, DTC 22/20, etc.)
INSERT INTO advocates (advocate_id, p105_roll_number, full_name, law_firm_reg_no, law_firm_name, office_town, office_building, county_code, registered_email, registered_phone, lsk_practising_status, is_vip_public_figure) VALUES
    ('22222222-2222-7222-8222-000000000001', 'P.105/14820/19', 'Charles Kingori Macharia',  'LF-2019-0412', 'Macharia & Co. Advocates',         'Nairobi', 'IPS Building, 4th Floor',         47, 'cmacharia@law-ke.example',   '+254722100001', 'SUSPENDED',  FALSE),
    ('22222222-2222-7222-8222-000000000002', 'P.105/15310/20', 'Njagi Nicholas Nyaga',      'LF-2020-0891', 'Njagi Nyaga & Associates',         'Nairobi', 'Reinsurance Plaza, 7th Floor',    47, 'nnyaga@law-ke.example',      '+254722100002', 'STRUCK_OFF', FALSE),
    ('22222222-2222-7222-8222-000000000003', 'P.105/11904/15', 'Boniface Omondi Onyango',   'LF-2015-0210', 'Onyango & Partners Advocates',     'Kisumu',  'Mega Plaza, 3rd Floor',           42, 'bonyango@law-ke.example',    '+254722100003', 'SUSPENDED',  FALSE),
    ('22222222-2222-7222-8222-000000000004', 'P.105/16205/21', 'Mercy Chebet Koech',        'LF-2021-1104', 'Koech & Kiprono Advocates',        'Eldoret', 'KVDA Plaza, 5th Floor',           27, 'mkoech@law-ke.example',      '+254722100004', 'SUSPENDED',  FALSE),
    ('22222222-2222-7222-8222-000000000005', 'P.105/09412/12', 'Victor Mwenda Gitonga',     'LF-2012-0088', 'Gitonga, Wambui & Co. Advocates',  'Nairobi', 'Hughes Building, 6th Floor',      47, 'vgitonga@law-ke.example',    '+254722100005', 'ACTIVE',     FALSE),
    ('22222222-2222-7222-8222-000000000006', 'P.105/13088/17', 'Zainab Abdullahi Mohamed',  'LF-2017-0533', 'Mohamed & Barasa Advocates',       'Mombasa', 'Ambalal House, 8th Floor',        1,  'zmohamed@law-ke.example',    '+254722100006', 'ACTIVE',     FALSE),
    ('22222222-2222-7222-8222-000000000007', 'P.105/04102/04', 'Hon. Alistair Kimani SC',   'LF-2004-0019', 'Kimani & Senior Partners LLP',     'Nairobi', 'Upper Hill Chambers, 12th Floor', 47, 'akimani.sc@law-ke.example',  '+254722100007', 'ACTIVE',     TRUE)
ON CONFLICT (advocate_id) DO NOTHING;

-- Conflict of Interest Registry entry for R31 demo (Supervisor Mutua conflicted with LF-2012-0088)
INSERT INTO officer_conflict_registry (officer_id, law_firm_reg_no, conflict_reason) VALUES
    ('11111111-1111-7111-8111-000000000006', 'LF-2012-0088', 'Former pupil-master relationship prior to OAG appointment');

-- Slide 7 Enforced Sanctions: 3 Suspensions + 1 Strike-Off
INSERT INTO advocate_sanctions (advocate_id, dtc_case_number, sanction_type, effective_from, effective_until, gazette_notice_ref) VALUES
    ('22222222-2222-7222-8222-000000000001', 'DTC 134/19', 'SUSPENSION', '2026-07-27', '2029-07-26', 'GN-2026-08911'),
    ('22222222-2222-7222-8222-000000000003', 'DTC 172/23', 'SUSPENSION', '2026-08-14', '2028-08-13', 'GN-2026-09402'),
    ('22222222-2222-7222-8222-000000000004', 'DTC 316/23', 'SUSPENSION', '2026-09-02', '2027-09-01', 'GN-2026-10115'),
    ('22222222-2222-7222-8222-000000000002', 'DTC 22/20',  'STRIKE_OFF', '2026-09-21', NULL,         'GN-2026-10412')
ON CONFLICT (dtc_case_number) DO NOTHING;

-- 5. KSL / LAW SCHOOL OUTREACH EVENTS (2 LECTURES, 1,330 STUDENTS) — guarded for idempotency
INSERT INTO outreach_events (institution_name, event_date, topic, attendee_count)
SELECT v.institution_name, v.event_date, v.topic, v.attendee_count
FROM (VALUES
    ('Kenya School of Law (Karen Campus)',     '2026-08-19'::date, 'Advocates Practice Ethics, Client Account Fiduciary Duties & SOPPEC Compliance', 840),
    ('University of Nairobi — Faculty of Law', '2026-09-11'::date, 'Preventing Professional Misconduct & Alternative Dispute Resolution in Legal Practice', 490)
) AS v(institution_name, event_date, topic, attendee_count)
WHERE NOT EXISTS (SELECT 1 FROM outreach_events);

-- 6. DETERMINISTIC GENERATION BASELINE FUNNEL, FILES, IHADR & TRIBUNAL DISPOSITIONS
-- Generates:
--   * 1,243 WALK_IN HelpForms + 416 Q1 registered complaints + 3,087 active legacy files = 3,433 active running files
--   * 79 IHADR referrals (21 CLOSED_RECONCILED + 58 escalated to Tribunal)
--   * 47 DT filings + 49 DT dispositions (37 DT_SETTLED, 6 DT_CONVICTED, 5 DT_WITHDRAWN, 1 DT_ABATED, 0 DT_ACQUITTED)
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
    -- Part A: Generate 1,243 Walk-In Counter Logs (first 416 convert to Q1 registered complaints; 827 remain inquiry-only walk-ins)
    FOR i IN 1..1243 LOOP
        v_hf_id := uuidv7();
        v_county := CASE
            WHEN i % 100 = 0 THEN 5  -- Lamu (<5 count to test K-Anonymity k>=5 suppression!)
            WHEN i % 4 = 0 THEN 47   -- Nairobi HQ
            WHEN i % 4 = 1 THEN 1    -- Mombasa
            WHEN i % 4 = 2 THEN 42   -- Kisumu
            ELSE 32                  -- Nakuru
        END;
        SELECT office_region_id INTO v_region FROM kenya_counties WHERE county_code = v_county;

        INSERT INTO help_forms (
            help_form_id, intake_channel, office_region_id, county_code,
            complainant_id_hash, complainant_pii_enc, narrative_text,
            citizen_readback_confirmed_at, converted_to_complaint
        ) VALUES (
            v_hf_id, 'WALK_IN', v_region, v_county,
            encode(sha256(('KE-NID-WALKIN-' || i)::bytea), 'hex'),
            '\xdeadbeef'::bytea,
            'Citizen walk-in inquiry/complaint #' || i || ' regarding advocate transaction.',
            NOW() - INTERVAL '30 days',
            (i <= 416)
        );

        -- First 416 represent Q1 FY 2026/27 registered complaints
        IF i <= 416 THEN
            v_comp_id := uuidv7();
            v_adv_id := CASE WHEN i % 2 = 0 THEN '22222222-2222-7222-8222-000000000005'::uuid ELSE '22222222-2222-7222-8222-000000000006'::uuid END;

            -- Map exact Slide 7 disposition & IHADR counts across the 416 Q1 records
            IF i BETWEEN 1 AND 21 THEN
                v_state := 'CLOSED_RECONCILED';          -- 21 IHADR Settled
            ELSIF i BETWEEN 22 AND 58 THEN
                v_state := 'DT_SETTLED';                 -- 37 DT Settled (part of 58 escalated from IHADR)
            ELSIF i BETWEEN 59 AND 64 THEN
                v_state := 'DT_CONVICTED';               -- 6 DT Convicted (part of 58 escalated from IHADR)
            ELSIF i BETWEEN 65 AND 69 THEN
                v_state := 'DT_WITHDRAWN';               -- 5 DT Withdrawn (part of 58 escalated from IHADR)
            ELSIF i = 70 THEN
                v_state := 'DT_ABATED';                  -- 1 DT Abated (part of 58 escalated from IHADR)
            ELSIF i BETWEEN 71 AND 79 THEN
                v_state := 'TRIBUNAL_PROSECUTION';       -- Remaining 9 of 58 IHADR escalated now in active DT prosecution
            ELSIF i BETWEEN 80 AND 117 THEN
                v_state := 'TRIBUNAL_PROSECUTION';       -- Additional active DT filings (total 47 in active DT prosecution)
            ELSE
                v_state := 'PRELIMINARY_INQUIRY';        -- Remaining active Q1 files (299 active)
            END IF;

            INSERT INTO complaints (
                complaint_id, acc_ref_number, help_form_id, primary_advocate_id,
                assigned_counsel_id, coi_attestation_signed_at, office_region_id, county_code,
                current_state, incident_date, complainant_csat_score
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
                CASE WHEN v_state LIKE 'CLOSED%' OR v_state LIKE 'DT_%' THEN 5 ELSE NULL END
            );

            -- Record IHADR mediation rows for all 79 IHADR-referred files (1..79)
            IF i BETWEEN 1 AND 79 THEN
                INSERT INTO ihadr_mediation_notes (
                    complaint_id, mediator_officer_id, without_prejudice_notes_enc, session_outcome
                ) VALUES (
                    v_comp_id,
                    '11111111-1111-7111-8111-000000000005',
                    '\xcafebabe'::bytea,
                    CASE WHEN i <= 21 THEN 'SETTLED' ELSE 'IMPASSE' END
                );
            END IF;

            -- Assign realistic Slide 6 SOPPEC violation proportions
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

            INSERT INTO complaint_allegations (complaint_id, count_number, soppec_code, claimed_amount)
            VALUES (v_comp_id, 1, v_soppec, 150000.00);
        END IF;
    END LOOP;

    -- Part B: Seed 3,087 Active Legacy Running Files (346 active Q1 + 3,087 legacy = 3,433 exact active running files!)
    FOR i IN 1..3087 LOOP
        v_hf_id := uuidv7();
        v_comp_id := uuidv7();
        v_channel := CASE WHEN i % 2 = 0 THEN 'ECITIZEN' ELSE 'EMAIL' END;

        INSERT INTO help_forms (
            help_form_id, intake_channel, office_region_id, county_code,
            complainant_id_hash, complainant_pii_enc, narrative_text, converted_to_complaint
        ) VALUES (
            v_hf_id, v_channel, 'NAIROBI_HQ', 47,
            encode(sha256(('KE-NID-LEGACY-' || i)::bytea), 'hex'),
            '\xdeadbeef'::bytea,
            'Legacy running file record #' || i,
            TRUE
        );

        INSERT INTO complaints (
            complaint_id, acc_ref_number, help_form_id, primary_advocate_id,
            assigned_counsel_id, office_region_id, county_code,
            current_state, incident_date, legacy_qr_barcode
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
            'ACC-LEG-2025-' || LPAD(i::text, 5, '0')
        );
    END LOOP;

    -- Part C: Exact Cent-Precision Client Recoveries = KES 24,794,270.00 
    -- Seeded on the first settled complaint (ACC/2026/00001) with bilateral confirmation
    INSERT INTO recovery_ledger_entries (
        complaint_id, entry_type, original_currency, original_amount, cbk_exchange_rate,
        external_tx_ref, complainant_confirmed_at, recorded_by_sub
    )
    SELECT
        complaint_id, 'INSTALLMENT_VERIFIED', 'KES', 24794270.00, 1.000000,
        'Q1-FY2627-VERIFIED-POOL', NOW() - INTERVAL '5 days', 'sub-mediator-otieno'
    FROM complaints WHERE acc_ref_number = 'ACC/2026/00001';

    -- Part D: Seed 105 CoGS Requests (97 APPROVED + 8 DENIED with statutory denial reason codes)
    FOR i IN 1..105 LOOP
        INSERT INTO cogs_requests (
            advocate_id,
            certificate_serial,
            ecitizen_payment_ref,
            ifmis_reconciled_at,
            status,
            denial_reason_code,
            decided_by_counsel_id,
            issued_at,
            expires_at
        ) VALUES (
            CASE WHEN i <= 97 THEN '22222222-2222-7222-8222-000000000005'::uuid ELSE '22222222-2222-7222-8222-000000000001'::uuid END,
            CASE WHEN i <= 97 THEN 'COGS-2026-' || LPAD(nextval('cogs_certificate_serial_seq')::text, 5, '0') ELSE NULL END,
            'ECIT-PAY-2026-' || LPAD(i::text, 6, '0'),
            NOW() - INTERVAL '2 days',
            CASE WHEN i <= 97 THEN 'APPROVED' ELSE 'DENIED' END,
            CASE WHEN i > 97 THEN 'ACTIVE_DT_SANCTION' ELSE NULL END,
            '11111111-1111-7111-8111-000000000002',
            CASE WHEN i <= 97 THEN NOW() - INTERVAL '2 days' ELSE NULL END,
            CASE WHEN i <= 97 THEN NOW() + INTERVAL '88 days' ELSE NULL END
        );
    END LOOP;
END
$$;

-- 7. SEED INITIAL GENESIS ENTRY IN APPEND-ONLY MERKLE AUDIT LOG 
INSERT INTO audit_merkle_log (
    actor_sub, actor_role, action_type, resource_table, resource_id,
    diff_payload, prev_entry_hash, entry_hash
) VALUES (
    'system-bootstrap', 'AUDITOR', 'GENESIS_BASELINE_SEED', 'mv_quarterly_acc_scorecard',
    '00000000-0000-7000-8000-000000000001',
    '{"baseline": "Q1_FY_2026_2027", "recovered_kes": "24794270.00"}'::jsonb,
    '0000000000000000000000000000000000000000000000000000000000000000',
    encode(sha256('ACCMIS-OAG-GENESIS-2026'::bytea), 'hex')
)
ON CONFLICT (entry_hash) DO NOTHING;

-- 8. REFRESH MATERIALIZED SCORECARD SO ALL 14 KPIs ARE IMMEDIATELY LIVE
REFRESH MATERIALIZED VIEW mv_quarterly_acc_scorecard;

COMMIT;