
-- ACCMIS KERNEL SCHEMA — POSTGRESQL 18.7
-- Office of the Attorney General (OAG) — Advocates Complaints Commission (ACC)
-- Enforces: uuidv7(), WITHOUT OVERLAPS, FORCE ROW LEVEL SECURITY, Append-Only Audit

BEGIN;

-- 1. EXTENSIONS & NON-SUPERUSER RLS ROLE SEPARATION
CREATE EXTENSION IF NOT EXISTS "vector";     -- pgvector for BGE-M3 1024-dim semantic clustering (R27)
CREATE EXTENSION IF NOT EXISTS "pg_trgm";    -- Trigram fuzzy advocate/firm/building search (R36)
CREATE EXTENSION IF NOT EXISTS "btree_gist"; -- Required for PG 18 WITHOUT OVERLAPS GiST PK on VARCHAR (R20)

DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'accmis_app_user') THEN
        CREATE ROLE accmis_app_user LOGIN
            NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;

-- 2. KENYA ADMINISTRATIVE & REGIONAL JURISDICTION MASTER (47 COUNTIES -> 8 OAG HUBS) (R01, R43)
CREATE TABLE kenya_counties (
    county_code INT PRIMARY KEY CHECK (county_code BETWEEN 1 AND 47),
    county_name VARCHAR(64) UNIQUE NOT NULL,
    office_region_id VARCHAR(32) NOT NULL CHECK (office_region_id IN (
        'NAIROBI_HQ', 'MOMBASA_REG', 'KISUMU_REG', 'NAKURU_REG',
        'ELDORET_REG', 'NYERI_REG', 'MERU_REG', 'GARISSA_REG'
    ))
);

-- 3. STAFF OFFICERS, CONFLICT-OF-INTEREST GRAPH & VICARIOUS TRAUMA CAPS (R31, R43)
CREATE TABLE staff_officers (
    officer_id UUID PRIMARY KEY DEFAULT uuidv7(),
    keycloak_sub VARCHAR(128) UNIQUE NOT NULL,
    staff_number VARCHAR(32) UNIQUE NOT NULL,
    full_name VARCHAR(160) NOT NULL,
    role_code VARCHAR(32) NOT NULL CHECK (role_code IN (
        'CLERK', 'COUNSEL', 'PROSECUTOR', 'MEDIATOR', 'SUPERVISOR', 'COMMISSIONER', 'AUDITOR', 'ADMIN'
    )),
    office_region_id VARCHAR(32) NOT NULL CHECK (office_region_id IN (
        'NAIROBI_HQ', 'MOMBASA_REG', 'KISUMU_REG', 'NAKURU_REG',
        'ELDORET_REG', 'NYERI_REG', 'MERU_REG', 'GARISSA_REG'
    )),
    active_trauma_cases_count INT NOT NULL DEFAULT 0 CHECK (active_trauma_cases_count >= 0),
    max_trauma_cap INT NOT NULL DEFAULT 5 CHECK (max_trauma_cap > 0),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 4. BITEMPORAL STATUTORY & CONSTITUTIONAL RULES ENGINE — ART. 50(2)(n)
-- Uses PostgreSQL 18 native SQL-standard WITHOUT OVERLAPS to forbid retroactive rule overwrites
CREATE TABLE statutory_rules_bitemporal (
    rule_code VARCHAR(64) NOT NULL,
    valid_period daterange NOT NULL,
    rule_value JSONB NOT NULL,
    gazette_citation VARCHAR(128) NOT NULL,
    approved_by_sub VARCHAR(128) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (rule_code, valid_period WITHOUT OVERLAPS)
);

-- 5. ADVOCATES ROLL, LAW FIRMS & SANCTIONS REGISTRY 
CREATE TABLE advocates (
    advocate_id UUID PRIMARY KEY DEFAULT uuidv7(),
    p105_roll_number VARCHAR(32) UNIQUE NOT NULL CHECK (p105_roll_number ~ '^P\.105/\d{4,6}/\d{2}$'),
    full_name VARCHAR(160) NOT NULL,
    law_firm_reg_no VARCHAR(32),
    law_firm_name VARCHAR(160),
    office_town VARCHAR(64),
    office_building VARCHAR(128),
    county_code INT REFERENCES kenya_counties(county_code),
    registered_email VARCHAR(255) NOT NULL,
    registered_phone VARCHAR(32) NOT NULL,
    lsk_practising_status VARCHAR(24) NOT NULL DEFAULT 'ACTIVE'
        CHECK (lsk_practising_status IN ('ACTIVE', 'INACTIVE', 'SUSPENDED', 'STRUCK_OFF', 'DECEASED')),
    is_vip_public_figure BOOLEAN NOT NULL DEFAULT FALSE, -- Auto-triggers RESTRICTED_ETHICAL_WALL (R29)
    last_lsk_sync_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_advocates_fuzzy_trgm ON advocates
    USING gin ((full_name || ' ' || COALESCE(law_firm_name, '') || ' ' || COALESCE(office_town, '') || ' ' || COALESCE(office_building, '')) gin_trgm_ops);
CREATE INDEX idx_advocates_firm_reg ON advocates (law_firm_reg_no);

CREATE TABLE officer_conflict_registry (
    conflict_id UUID PRIMARY KEY DEFAULT uuidv7(),
    officer_id UUID NOT NULL REFERENCES staff_officers(officer_id) ON DELETE CASCADE,
    advocate_id UUID REFERENCES advocates(advocate_id) ON DELETE CASCADE,
    law_firm_reg_no VARCHAR(32),
    conflict_reason TEXT NOT NULL,
    declared_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (advocate_id IS NOT NULL OR law_firm_reg_no IS NOT NULL)
);

CREATE TABLE advocate_sanctions (
    sanction_id UUID PRIMARY KEY DEFAULT uuidv7(),
    advocate_id UUID NOT NULL REFERENCES advocates(advocate_id),
    dtc_case_number VARCHAR(32) UNIQUE NOT NULL,
    sanction_type VARCHAR(24) NOT NULL CHECK (sanction_type IN ('SUSPENSION', 'STRIKE_OFF', 'ADMONISHMENT', 'FINE')),
    effective_from DATE NOT NULL,
    effective_until DATE,
    hc_stay_order_ref VARCHAR(64),       -- High Court s.62 Stay of Execution pending appeal (R21)
    reinstatement_order_ref VARCHAR(64), -- Chief Justice s.71 Restoration to Roll (R21)
    gazette_notice_ref VARCHAR(64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_advocate_sanctions_active ON advocate_sanctions (advocate_id)
    WHERE sanction_type IN ('SUSPENSION', 'STRIKE_OFF')
      AND hc_stay_order_ref IS NULL
      AND reinstatement_order_ref IS NULL;

-- Dynamic view evaluating CURRENT_DATE at query time (PostgreSQL forbids CURRENT_DATE in STORED generated columns)
CREATE OR REPLACE VIEW v_active_advocate_sanctions AS
SELECT *
FROM advocate_sanctions
WHERE sanction_type IN ('SUSPENSION', 'STRIKE_OFF')
  AND hc_stay_order_ref IS NULL
  AND reinstatement_order_ref IS NULL
  AND effective_from <= CURRENT_DATE
  AND (effective_until IS NULL OR effective_until >= CURRENT_DATE);

-- 6. OMNICHANNEL INTAKE & HELP FORMS (SEPARATED FROM REGISTERED COMPLAINTS) 
CREATE TABLE help_forms (
    help_form_id UUID PRIMARY KEY DEFAULT uuidv7(),
    intake_channel VARCHAR(24) NOT NULL CHECK (intake_channel IN (
        'ECITIZEN', 'WALK_IN', 'VOICE_KIOSK', 'EMAIL', 'USSD', 'SUA_SPONTE'
    )),
    office_region_id VARCHAR(32) NOT NULL DEFAULT 'NAIROBI_HQ',
    county_code INT REFERENCES kenya_counties(county_code),
    huduma_centre_code VARCHAR(32),
    complainant_id_hash VARCHAR(64) NOT NULL,
    complainant_pii_enc BYTEA NOT NULL, -- Envelope encrypted via OpenBao KMS
    is_whistleblower_protected BOOLEAN NOT NULL DEFAULT FALSE, -- Witness Protection Act Cap 79 (R28)
    whistleblower_token VARCHAR(24) UNIQUE CHECK (whistleblower_token IS NULL OR whistleblower_token ~ '^INF-\d{4}-\d{3}$'),
    is_pauperis_waiver_approved BOOLEAN NOT NULL DEFAULT FALSE, -- Constitution Art. 48 fee waiver (R33)
    ecitizen_waiver_voucher VARCHAR(64),
    is_vexatious_flagged BOOLEAN NOT NULL DEFAULT FALSE, -- Rate-limit / serial bad-faith flag (R44)
    crisis_flag VARCHAR(24) NOT NULL DEFAULT 'NONE'
        CHECK (crisis_flag IN ('NONE', 'SELF_HARM_ALERT', 'VIOLENCE_THREAT')), -- Crisis Guard 1199 (R13)
    narrative_text TEXT NOT NULL,
    narrative_language VARCHAR(16) NOT NULL DEFAULT 'en' CHECK (narrative_language IN ('en', 'sw', 'sheng', 'ksl')),
    narrative_embedding vector(1024), -- BGE-M3 multilingual dense vector (R27)
    citizen_readback_confirmed_at TIMESTAMPTZ, -- Mandatory Confirm/Thibitisha gate (R11)
    converted_to_complaint BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_help_forms_id_hash ON help_forms (complainant_id_hash, created_at DESC);
CREATE INDEX idx_help_forms_embedding_hnsw ON help_forms USING hnsw (narrative_embedding vector_cosine_ops);

-- 7. REGISTERED STATUTORY COMPLAINTS & CASE LIFECYCLE STATE MACHINE 
CREATE TABLE complaints (
    complaint_id UUID PRIMARY KEY DEFAULT uuidv7(),
    acc_ref_number VARCHAR(32) UNIQUE NOT NULL CHECK (acc_ref_number ~ '^ACC/\d{4}/\d{5}$'),
    help_form_id UUID UNIQUE NOT NULL REFERENCES help_forms(help_form_id),
    primary_advocate_id UUID REFERENCES advocates(advocate_id), -- Nullable only if unlisted quack (R36)
    assigned_counsel_id UUID REFERENCES staff_officers(officer_id),
    coi_attestation_signed_at TIMESTAMPTZ, -- Mandatory non-conflict sign-off on first open (R31)
    office_region_id VARCHAR(32) NOT NULL DEFAULT 'NAIROBI_HQ',
    county_code INT REFERENCES kenya_counties(county_code),
    current_state VARCHAR(32) NOT NULL DEFAULT 'REGISTERED' CHECK (current_state IN (
        'STAGED', 'LEGACY_STAGED', 'REGISTERED', 'PRELIMINARY_INQUIRY',
        'AWAITING_HC_TAXATION', 'IHADR_ACTIVE', 'AWAITING_SUPERVISOR',
        'AWAITING_COMMISSION_SITTING', 'TRIBUNAL_PROSECUTION',
        'CLOSED_NO_PRIMA_FACIE', 'CLOSED_RECONCILED',
        'DT_SETTLED', 'DT_CONVICTED', 'DT_WITHDRAWN', 'DT_ABATED', 'DT_ACQUITTED'
    )),
    security_tier VARCHAR(32) NOT NULL DEFAULT 'STANDARD'
        CHECK (security_tier IN ('STANDARD', 'RESTRICTED_ETHICAL_WALL')), -- VIP / FIDO2 wall (R29)
    ethical_wall_panel_subs TEXT[] NOT NULL DEFAULT '{}',
    incident_date DATE NOT NULL,
    incident_age_years NUMERIC(5,2) NOT NULL DEFAULT 0,
    fraud_concealment_pleaded BOOLEAN NOT NULL DEFAULT FALSE,
    is_limitation_flagged BOOLEAN NOT NULL DEFAULT FALSE, -- >6 years Cap 22 filter (R24)
    is_high_distress_case BOOLEAN NOT NULL DEFAULT FALSE, -- Vicarious trauma cap tracking (R31)
    master_docket_id UUID REFERENCES complaints(complaint_id),
    cluster_type VARCHAR(32) CHECK (cluster_type IN ('SYNDICATE_MASS_VICTIM', 'ORPHANED_RECEIVERSHIP')), -- R26, R27
    reopened_from_complaint_id UUID REFERENCES complaints(complaint_id), -- Case re-opening continuity (R22)
    estate_representative_id_hash VARCHAR(64), -- Cap 26 / Cap 160 Succession substitution (R25)
    estate_representative_pii_enc BYTEA,
    parallel_police_ob VARCHAR(64),   -- Parallel criminal OB cross-reference (R23)
    parallel_civil_suit VARCHAR(64),  -- Parallel civil court suit cross-reference (R23)
    legacy_qr_barcode VARCHAR(64) UNIQUE CHECK (legacy_qr_barcode IS NULL OR legacy_qr_barcode ~ '^ACC-LEG-\d{4}-\d{5}$'),
    legal_hold_active BOOLEAN NOT NULL DEFAULT FALSE, -- Blocks OAIS purge during subpoena/appeal (R34, R35)
    complainant_csat_score INT CHECK (complainant_csat_score BETWEEN 1 AND 5), -- Goodhart's Law pulse (R31)
    s53_notice_served_at TIMESTAMPTZ,
    s53_response_deadline_at TIMESTAMPTZ,
    closed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_complaints_state_region ON complaints (current_state, office_region_id);
CREATE INDEX idx_complaints_advocate ON complaints (primary_advocate_id);
CREATE INDEX idx_complaints_master_docket ON complaints (master_docket_id) WHERE master_docket_id IS NOT NULL;

-- 8. ALL 13 SOPPEC VIOLATION COUNTS (1-TO-MANY PREVENTING DOUBLE COUNTING) 
CREATE TABLE complaint_allegations (
    allegation_id UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id UUID NOT NULL REFERENCES complaints(complaint_id) ON DELETE CASCADE,
    count_number INT NOT NULL DEFAULT 1 CHECK (count_number >= 1),
    soppec_code VARCHAR(36) NOT NULL CHECK (soppec_code IN (
        'WITHHOLDING_FUNDS', 'FAILURE_TO_ACCOUNT', 'FAILURE_RENDER_SERVICES',
        'FAILURE_INFORM_CLIENTS', 'LACK_OF_INTEGRITY', 'OVERCHARGING',
        'WITHOUT_INSTRUCTIONS', 'WITHHOLDING_DOCUMENTS', 'BREACH_UNDERTAKING',
        'NO_PRACTISING_CERT', 'DISHONOURED_CHEQUE', 'NO_ACC_RESPONSE',
        'CONFLICT_OF_INTEREST'
    )),
    claimed_currency CHAR(3) NOT NULL DEFAULT 'KES',
    claimed_amount NUMERIC(15,2) NOT NULL DEFAULT 0.00 CHECK (claimed_amount >= 0),
    ai_suggested_code VARCHAR(36),
    ai_confidence_score NUMERIC(4,3),
    respondent_plea_posture VARCHAR(36) CHECK (respondent_plea_posture IN (
        'ADMIT_AND_PROPOSE_SETTLEMENT', 'DENY_WITH_SUBSTANTIVE_DEFENCE',
        'PLEAD_FEE_DISPUTE_TAXATION', 'PRELIMINARY_OBJECTION'
    )),
    respondent_reply_text TEXT, -- Structured count-by-count reply 
    outcome_status VARCHAR(24) NOT NULL DEFAULT 'OPEN'
        CHECK (outcome_status IN ('OPEN', 'SETTLED_IHADR', 'PROVEN_DT', 'DISMISSED', 'WITHDRAWN', 'ABATED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (complaint_id, count_number)
);

-- Enforce at most one auto-appended s.53 NO_ACC_RESPONSE contempt count per complaint 
CREATE UNIQUE INDEX idx_unique_no_acc_response_per_complaint
    ON complaint_allegations (complaint_id) WHERE soppec_code = 'NO_ACC_RESPONSE';

-- 9. EVIDENCE ACT CAP 80 SECTION 106B SEALED ARTIFACTS & ZERO-CUSTODY RECEIPTS 
CREATE TABLE evidence_objects (
    evidence_id UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id UUID REFERENCES complaints(complaint_id),
    help_form_id UUID NOT NULL REFERENCES help_forms(help_form_id),
    linked_allegation_ids UUID[] NOT NULL DEFAULT '{}',
    exhibit_label VARCHAR(64), -- e.g., 'Exhibit C-1' or 'Exhibit R-1' 
    exhibit_description TEXT,
    original_filename VARCHAR(255) NOT NULL,
    mime_type VARCHAR(128) NOT NULL,
    byte_size BIGINT NOT NULL CHECK (byte_size > 0),
    seaweed_worm_key VARCHAR(255) UNIQUE NOT NULL,
    sha256_digest CHAR(64) NOT NULL,
    rfc3161_timestamp_token BYTEA NOT NULL,
    pqc_mldsa_signature BYTEA NOT NULL,
    s106b_certificate_worm_key VARCHAR(255) NOT NULL,
    is_physical_original_returned BOOLEAN NOT NULL DEFAULT TRUE, -- Zero-Custody policy 
    physical_exhibit_bag_barcode VARCHAR(64) UNIQUE,
    tamper_forensics_flag VARCHAR(32) NOT NULL DEFAULT 'CLEAN'
        CHECK (tamper_forensics_flag IN ('CLEAN', 'SUSPECT_METADATA_ALTERED', 'DUPLICATE_TX_REF')), -- R18
    ocr_extracted_text TEXT,
    ocr_bounding_boxes JSONB,
    uploaded_by_sub VARCHAR(128) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Physical original retained requires mandatory serialized barcode bag 
    CHECK (is_physical_original_returned = TRUE OR physical_exhibit_bag_barcode IS NOT NULL)
);

-- 10. IHADR 'WITHOUT PREJUDICE' MEDIATION VAULT — KERNEL ROW-LEVEL SECURITY 
CREATE TABLE ihadr_mediation_notes (
    note_id UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id UUID NOT NULL REFERENCES complaints(complaint_id),
    mediator_officer_id UUID NOT NULL REFERENCES staff_officers(officer_id),
    session_date TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    without_prejudice_notes_enc BYTEA NOT NULL,
    settlement_offer_kes NUMERIC(15,2),
    session_outcome VARCHAR(24) NOT NULL DEFAULT 'IN_PROGRESS'
        CHECK (session_outcome IN ('IN_PROGRESS', 'SETTLED', 'IMPASSE')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE ihadr_mediation_notes ENABLE ROW LEVEL SECURITY;
ALTER TABLE ihadr_mediation_notes FORCE ROW LEVEL SECURITY;

CREATE POLICY ihadr_without_prejudice_firewall
    ON ihadr_mediation_notes
    FOR ALL
    USING (current_setting('app.user_role', true) IN ('MEDIATOR', 'AUDITOR'))
    WITH CHECK (current_setting('app.user_role', true) = 'MEDIATOR');

-- 11. NON-CUSTODIAL MULTI-CURRENCY RECOVERY LEDGER — PFM ACT 2012 
CREATE TABLE recovery_ledger_entries (
    entry_id UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id UUID NOT NULL REFERENCES complaints(complaint_id),
    entry_type VARCHAR(24) NOT NULL CHECK (entry_type IN (
        'AGREED_PRINCIPAL', 'STATUTORY_INTEREST', 'TAXED_COSTS_OFFSET',
        'INSTALLMENT_VERIFIED', 'COURT_OFFSET'
    )),
    original_currency CHAR(3) NOT NULL DEFAULT 'KES',
    original_amount NUMERIC(15,2) NOT NULL CHECK (original_amount > 0),
    cbk_exchange_rate NUMERIC(12,6) NOT NULL DEFAULT 1.000000 CHECK (cbk_exchange_rate > 0),
    kes_equivalent NUMERIC(15,2) GENERATED ALWAYS AS (ROUND(original_amount * cbk_exchange_rate, 2)) STORED,
    external_tx_ref VARCHAR(64) UNIQUE, -- Blocks recycled M-Pesa / RTGS receipts across cases 
    evidence_id UUID REFERENCES evidence_objects(evidence_id),
    installment_due_date DATE,
    complainant_confirmed_at TIMESTAMPTZ, -- Bilateral verification gate before counting as recovered 
    recorded_by_sub VARCHAR(128) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 12. CERTIFICATES OF GOOD STANDING (CoGS) & IFMIS FEE RECONCILIATION 
CREATE SEQUENCE cogs_certificate_serial_seq
    AS INT
    START WITH 1
    MINVALUE 1
    MAXVALUE 99999
    CYCLE; -- Cycles yearly via application logic

CREATE TABLE cogs_requests (
    cogs_id UUID PRIMARY KEY DEFAULT uuidv7(),
    advocate_id UUID NOT NULL REFERENCES advocates(advocate_id),
    certificate_serial VARCHAR(32) UNIQUE CHECK (certificate_serial IS NULL OR certificate_serial ~ '^COGS-\d{4}-\d{5}$'),
    ecitizen_payment_ref VARCHAR(64) UNIQUE NOT NULL,
    application_fee_kes NUMERIC(10,2) NOT NULL DEFAULT 1000.00,
    ifmis_reconciled_at TIMESTAMPTZ, -- National Treasury IFMIS revenue reconciliation 
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'PENDING_REVIEW', 'APPROVED', 'DENIED', 'REVOKED')),
    denial_reason_code VARCHAR(36) CHECK (denial_reason_code IN (
        'ACTIVE_DT_SANCTION', 'LSK_ROLL_INACTIVE', 'UNANSWERED_S53_CONTEMPT', 'PENDING_TRIBUNAL_PROSECUTION'
    )),
    decided_by_counsel_id UUID REFERENCES staff_officers(officer_id),
    signed_pdf_worm_key VARCHAR(255),
    qr_cbor_signature_hex TEXT,
    issued_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Constitution Art. 47 Fair Administrative Action: Denials MUST carry a statutory reason code 
    CHECK (status <> 'DENIED' OR denial_reason_code IS NOT NULL)
);

-- 13. MULTI-CHANNEL PROOF-OF-SERVICE LOGS — DEFEATING JUDICIAL REVIEW CHALLENGES 
CREATE TABLE notification_service_logs (
    notification_id UUID PRIMARY KEY DEFAULT uuidv7(),
    complaint_id UUID NOT NULL REFERENCES complaints(complaint_id),
    recipient_type VARCHAR(24) NOT NULL CHECK (recipient_type IN ('RESPONDENT_ADVOCATE', 'COMPLAINANT', 'LSK_DT')),
    channel VARCHAR(24) NOT NULL CHECK (channel IN ('LSK_EMAIL', 'ECITIZEN_PORTAL', 'GOV_SMS', 'USSD')),
    recipient_address_masked VARCHAR(128) NOT NULL,
    provider_message_id VARCHAR(128),
    delivery_status VARCHAR(24) NOT NULL DEFAULT 'QUEUED'
        CHECK (delivery_status IN ('QUEUED', 'DISPATCHED', 'DELIVERED', 'READ_CONFIRMED', 'FAILED')),
    dispatched_at TIMESTAMPTZ,
    delivered_at TIMESTAMPTZ,
    read_receipt_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 14. COMMISSION SITTING ORDER BOOK & OUTREACH EVENTS 
CREATE TABLE commission_sitting_orders (
    order_id UUID PRIMARY KEY DEFAULT uuidv7(),
    sitting_date DATE NOT NULL,
    complaint_id UUID NOT NULL REFERENCES complaints(complaint_id),
    resolution_type VARCHAR(32) NOT NULL CHECK (resolution_type IN (
        'DISMISS_NO_PRIMA_FACIE', 'REFER_TO_TRIBUNAL', 'ISSUE_S53_ORDER', 'APPROVE_SUA_SPONTE'
    )),
    quorum_commissioner_subs TEXT[] NOT NULL CHECK (array_length(quorum_commissioner_subs, 1) >= 3),
    gazette_notice_worm_key VARCHAR(255),
    signed_order_worm_key VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE outreach_events (
    outreach_id UUID PRIMARY KEY DEFAULT uuidv7(),
    institution_name VARCHAR(160) NOT NULL, -- e.g., 'Kenya School of Law (Karen)'
    event_date DATE NOT NULL,
    topic VARCHAR(255) NOT NULL,
    attendee_count INT NOT NULL CHECK (attendee_count > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 15. APPEND-ONLY SHA-256 HASH-CHAINED AUDIT MERKLE LOG 
CREATE TABLE audit_merkle_log (
    seq_id BIGSERIAL PRIMARY KEY,
    actor_sub VARCHAR(128) NOT NULL,
    actor_role VARCHAR(32) NOT NULL,
    break_glass_approver_sub VARCHAR(128), -- Dual-custody approver for VIP / E-Discovery 
    action_type VARCHAR(64) NOT NULL,
    resource_table VARCHAR(64) NOT NULL,
    resource_id UUID NOT NULL,
    diff_payload JSONB NOT NULL DEFAULT '{}'::jsonb, -- Populated via PG 18 RETURNING old., new.
    prev_entry_hash CHAR(64) UNIQUE NOT NULL,
    entry_hash CHAR(64) UNIQUE NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION prevent_audit_log_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'ERR_IMMUTABLE_AUDIT_LOG: audit_merkle_log is strictly append-only under Evidence Act s.106B';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_immutable_audit_merkle_log
    BEFORE UPDATE OR DELETE ON audit_merkle_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_log_mutation();

-- 16. GRANT LEAST-PRIVILEGE PERMISSIONS TO NON-SUPERUSER APPLICATION ROLE
GRANT USAGE ON SCHEMA public TO accmis_app_user;
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO accmis_app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO accmis_app_user;

-- Grant UPDATE only on mutable operational tables (statutory_rules_bitemporal, evidence_objects,
-- recovery_ledger_entries, and audit_merkle_log remain append-only / immutable)
GRANT UPDATE ON
    help_forms,
    complaints,
    complaint_allegations,
    ihadr_mediation_notes,
    cogs_requests,
    notification_service_logs,
    staff_officers,
    advocates,
    advocate_sanctions
TO accmis_app_user;
GRANT UPDATE, DELETE ON officer_conflict_registry TO accmis_app_user;

-- Strictly revoke UPDATE/DELETE on audit_merkle_log even at the role privilege level
REVOKE UPDATE, DELETE ON audit_merkle_log FROM accmis_app_user;

COMMIT;