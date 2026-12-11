-- ACCMIS REFERENCE DATA (no personal or sample rows)
--
-- This file is loaded by `make seed` on every environment, including production.
-- It may contain ONLY reference data: the 47 Kenyan counties / 8 OAG regions and the
-- bitemporal statutory rules. Advocates, certificates, complaints, staff personas,
-- outreach KPI rows and any other sample row belong in db/seeds/demo/ and are loaded
-- only by `make seed-demo` (DEMO_MODE=true, ENV != production).
--
-- Idempotent: safe to run on an empty database and to re-run.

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
    ('COGS_APPLICATION_FEE_KES', '[2020-01-01,)', '{"fee_kes": "1000.00", "validity_days": 90}'::jsonb, 'OAG Treasury Fee Schedule 2020', 'commissioner_chair'),
    -- Placeholder pending counsel review: no statute fixes this range. The API falls back to
    -- 1..12 when the row is absent; the value is never hard-coded as 36.
    ('SAFE_HARBOR_MONTHS_RANGE', '[2015-01-01,)', '{"min_months": 1, "max_months": 12, "status": "PENDING_COUNSEL_REVIEW"}'::jsonb, 'PENDING COUNSEL REVIEW (not gazetted)', 'pending_counsel_review')
ON CONFLICT DO NOTHING;

COMMIT;
