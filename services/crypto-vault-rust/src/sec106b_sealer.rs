//! Kenya Evidence Act (Cap 80) s.106B sealing and verification (R07).
//!
//! Persistence protocol (M-17), all keys content-addressed by `(evidence_id, sha256)`:
//! 1. `worm/evidence/{ref}/{evidence_id}/{sha256}.bin`   — sanitized bytes (idempotent PUT)
//! 2. `{evidence_key}.seal.json`                         — signed seal record = COMMIT POINT
//! 3. `worm/s106b-certs/{ref}/{evidence_id}/{sha256}.pdf` — certificate, rendered
//!    deterministically from the record (idempotent PUT)
//!
//! A failure after (1) leaves an object whose key the client can reach simply by retrying
//! the same upload: the digest is recomputed and the same key is hit. Once (2) exists, a retry
//! adopts the committed record (same timestamp + signatures) and repairs (3) if missing.
//! Storage failures surface as UNAVAILABLE (retryable), never INVALID_ARGUMENT.
//!
//! The seal record is the single source of truth for verification (M-02, M-04): the verifier
//! re-derives the signed transcript from the stored record, so signer and verifier always
//! agree on the signed bytes, and a missing caller-side signature can never yield "valid".

use crate::{
    canonical::Transcript,
    cdr_sanitizer::disarm_and_reconstruct,
    keyring::{VaultKeyring, VerifyError},
    pdf_render::{Block, PdfBuilder},
    rfc3161,
    s3_worm::{self, StorageError},
};
use aws_sdk_s3::Client as S3Client;
use base64::{engine::general_purpose::STANDARD as B64, Engine as _};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use tonic::Status;
use zeroize::Zeroizing;

/// Raw evidence bytes. Zeroed (volatile writes, whole capacity) on every drop path, including
/// request cancellation, stream errors and validation failures (M-13).
pub type EvidenceBuffer = Zeroizing<Vec<u8>>;

pub const SEAL_CTX: &[u8] = b"ACCMIS-S106B-SEAL-v1";
pub const MAX_EVIDENCE_BYTES: usize = 64 * 1024 * 1024;
/// CDR re-encoding can grow images (e.g. JPEG -> PNG); bound what verification will buffer.
pub const MAX_SANITIZED_BYTES: usize = 4 * MAX_EVIDENCE_BYTES;

#[derive(Debug, thiserror::Error)]
pub enum SealError {
    #[error("ERR_EMPTY_EVIDENCE_PAYLOAD: raw payload cannot be empty")]
    EmptyPayload,
    #[error("ERR_PAYLOAD_TOO_LARGE: evidence exceeds 64 MiB limit")]
    PayloadTooLarge,
    #[error(transparent)]
    Cdr(#[from] crate::cdr_sanitizer::CdrError),
    #[error("ERR_TASK_JOIN: {0}")]
    TaskJoin(String),
    #[error(transparent)]
    Storage(#[from] StorageError),
    #[error(transparent)]
    Tsa(#[from] rfc3161::TsaError),
    #[error(transparent)]
    Keyring(#[from] crate::keyring::KeyringError),
    #[error("ERR_SEAL_RECORD_CORRUPT: {0}")]
    CorruptRecord(String),
    #[error("ERR_PDF: {0}")]
    Pdf(#[from] crate::pdf_render::PdfError),
}

impl From<SealError> for Status {
    fn from(e: SealError) -> Self {
        match e {
            SealError::EmptyPayload | SealError::Cdr(_) => Status::invalid_argument(e.to_string()),
            SealError::PayloadTooLarge => Status::resource_exhausted(e.to_string()),
            SealError::Storage(s) => s.into(),
            SealError::Tsa(_) => Status::unavailable(e.to_string()),
            SealError::CorruptRecord(_) => Status::data_loss(e.to_string()),
            SealError::TaskJoin(_) | SealError::Keyring(_) | SealError::Pdf(_) => Status::internal(e.to_string()),
        }
    }
}

pub struct SealInput {
    pub evidence_id: String,
    pub complaint_ref: String,
    pub declared_mime_type: String,
    pub original_filename: String,
    pub uploader_sub: String,
    pub intake_channel: String,
    pub is_physical_original_returned: bool,
    pub physical_exhibit_bag_barcode: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct SealRecord {
    pub version: u32,
    pub key_id: String,
    pub evidence_id: String,
    pub complaint_ref: String,
    pub declared_mime_type: String,
    pub stored_content_type: String,
    pub original_filename: String,
    pub uploader_sub: String,
    pub intake_channel: String,
    pub is_physical_original_returned: bool,
    pub physical_exhibit_bag_barcode: String,
    pub sha256_digest: String,
    pub sanitized_byte_size: i64,
    pub sealed_at_utc: String,
    pub rfc3161_token_b64: String,
    pub rfc3161_gen_time: String,
    pub evidence_worm_key: String,
    pub certificate_worm_key: String,
    pub ed25519_sig_hex: String,
    pub mldsa65_sig_hex: String,
}

impl SealRecord {
    /// Versioned, length-prefixed signed transcript. Covers every field except the signatures.
    pub fn statement(&self) -> Vec<u8> {
        Transcript::new("ACCMIS-S106B-SEAL")
            .field("version", self.version.to_string())
            .field("key_id", &self.key_id)
            .field("evidence_id", &self.evidence_id)
            .field("complaint_ref", &self.complaint_ref)
            .field("declared_mime_type", &self.declared_mime_type)
            .field("stored_content_type", &self.stored_content_type)
            .field("original_filename", &self.original_filename)
            .field("uploader_sub", &self.uploader_sub)
            .field("intake_channel", &self.intake_channel)
            .field("physical_original_returned", [u8::from(self.is_physical_original_returned)])
            .field("physical_exhibit_bag_barcode", &self.physical_exhibit_bag_barcode)
            .field("sha256_digest", &self.sha256_digest)
            .field("sanitized_byte_size", self.sanitized_byte_size.to_string())
            .field("sealed_at_utc", &self.sealed_at_utc)
            .field("rfc3161_token_sha256", Sha256::digest(self.rfc3161_token_b64.as_bytes()))
            .field("evidence_worm_key", &self.evidence_worm_key)
            .field("certificate_worm_key", &self.certificate_worm_key)
            .finish()
    }

    pub fn rfc3161_token(&self) -> Vec<u8> {
        B64.decode(&self.rfc3161_token_b64).unwrap_or_default()
    }

    pub fn mldsa65_sig(&self) -> Vec<u8> {
        hex::decode(&self.mldsa65_sig_hex).unwrap_or_default()
    }

    pub fn verify_signatures(&self, keyring: &VaultKeyring) -> Result<(), VerifyError> {
        let ed = hex::decode(&self.ed25519_sig_hex).map_err(|_| VerifyError::Ed25519Invalid)?;
        let ml = hex::decode(&self.mldsa65_sig_hex).map_err(|_| VerifyError::MlDsaInvalid)?;
        keyring.verify_hybrid(&self.key_id, SEAL_CTX, &self.statement(), &ed, &ml)
    }
}

pub fn seal_record_key(evidence_worm_key: &str) -> String {
    format!("{evidence_worm_key}.seal.json")
}

pub fn is_evidence_key(key: &str) -> bool {
    key.starts_with("worm/evidence/") && key.ends_with(".bin") && !key.contains("..")
}

fn stored_content_type(declared: &str) -> &'static str {
    // CDR normalizes every raster format to PNG; PDFs stay PDFs.
    if declared.trim().eq_ignore_ascii_case("application/pdf") { "application/pdf" } else { "image/png" }
}

/// Renders the s.106B(4) certificate deterministically from the committed record.
pub fn render_certificate(record: &SealRecord) -> Result<Vec<u8>, SealError> {
    let created = chrono::DateTime::parse_from_rfc3339(&record.sealed_at_utc)
        .map(|d| d.with_timezone(&chrono::Utc))
        .map_err(|_| SealError::CorruptRecord("sealed_at_utc".into()))?;
    let eat = match chrono::FixedOffset::east_opt(3 * 3600) {
        Some(offset) => created.with_timezone(&offset).format("%Y-%m-%d %H:%M:%S").to_string(),
        None => created.to_rfc3339(),
    };
    let mut pdf = PdfBuilder::new_at("Certificate under Section 106B(4), Evidence Act (Cap. 80)", created);
    let tsa_line = if record.rfc3161_token_b64.is_empty() {
        "RFC 3161 timestamp: NOT OBTAINED (development mode; not admissible as a timestamped seal)".to_string()
    } else {
        format!("RFC 3161 timestamp (TSA genTime): {}", record.rfc3161_gen_time)
    };
    pdf.add_blocks(&[
        Block::Title("REPUBLIC OF KENYA - OFFICE OF THE ATTORNEY GENERAL".into()),
        Block::Heading("ADVOCATES COMPLAINTS COMMISSION".into()),
        Block::Heading("CERTIFICATE OF ELECTRONIC EVIDENCE - SECTION 106B(4), EVIDENCE ACT (CAP. 80)".into()),
        Block::Spacer,
        Block::Para(format!("Complaint / Help Form reference: {}", record.complaint_ref)),
        Block::Para(format!("Evidence identifier: {}", record.evidence_id)),
        Block::Para(format!("Original filename: {}", record.original_filename)),
        Block::Para(format!("Declared type: {}   Stored (sanitized) type: {}", record.declared_mime_type, record.stored_content_type)),
        Block::Para(format!("Intake channel: {}   Uploaded by: {}", record.intake_channel, record.uploader_sub)),
        Block::Para(format!(
            "Physical original returned to owner: {}   Exhibit bag barcode: {}",
            if record.is_physical_original_returned { "YES" } else { "NO" },
            if record.physical_exhibit_bag_barcode.is_empty() { "N/A" } else { &record.physical_exhibit_bag_barcode }
        )),
        Block::Para(format!("Sealed at: {} (EAT {eat})", record.sealed_at_utc)),
        Block::Para(tsa_line),
        Block::Spacer,
        Block::Heading("Identification of the electronic record".into()),
        Block::Mono(format!("SHA-256: {}", record.sha256_digest)),
        Block::Mono(format!("Size (bytes, after content disarm & reconstruction): {}", record.sanitized_byte_size)),
        Block::Mono(format!("WORM object: {}", record.evidence_worm_key)),
        Block::Spacer,
        Block::Para(
            "The record was received through the ACCMIS intake system in the ordinary course of the Commission's \
             activities, subjected to automated content disarm and reconstruction, and stored in write-once \
             (WORM) storage. The digest above identifies the stored record; any alteration changes the digest."
                .into(),
        ),
        Block::Spacer,
        Block::Heading("Hybrid electronic seal (Ed25519 + FIPS 204 ML-DSA-65)".into()),
        Block::Mono(format!("Key id: {}   FIPS 204 context: {}", record.key_id, String::from_utf8_lossy(SEAL_CTX))),
        Block::Mono(format!("Ed25519: {}", record.ed25519_sig_hex)),
        Block::Mono(format!("ML-DSA-65: {}", record.mldsa65_sig_hex)),
    ])?;
    let (bytes, _) = pdf.finish(None)?;
    Ok(bytes)
}

pub struct SealDeps<'a> {
    pub s3: &'a S3Client,
    pub bucket: &'a str,
    pub keyring: &'a VaultKeyring,
    pub http: &'a reqwest::Client,
    pub tsa_url: Option<&'a str>,
}

async fn load_record(deps: &SealDeps<'_>, record_key: &str) -> Result<Option<SealRecord>, SealError> {
    match s3_worm::get_worm_object_bounded(deps.s3, deps.bucket, record_key, 256 * 1024).await {
        Ok(bytes) => serde_json::from_slice(&bytes)
            .map(Some)
            .map_err(|e| SealError::CorruptRecord(e.to_string())),
        Err(StorageError::NotFound(_)) => Ok(None),
        Err(e) => Err(e.into()),
    }
}

async fn ensure_certificate(deps: &SealDeps<'_>, record: &SealRecord) -> Result<(), SealError> {
    let rec = record.clone();
    let pdf = tokio::task::spawn_blocking(move || render_certificate(&rec))
        .await
        .map_err(|e| SealError::TaskJoin(e.to_string()))??;
    let digest = hex::encode(Sha256::digest(&pdf));
    s3_worm::put_worm_object_idempotent(
        deps.s3,
        deps.bucket,
        &record.certificate_worm_key,
        pdf,
        "application/pdf",
        &digest,
        "Kenya-Evidence-Act-Cap80-s106B-4",
    )
    .await?;
    Ok(())
}

pub async fn seal_and_persist_evidence(
    deps: &SealDeps<'_>,
    input: SealInput,
    raw_payload: EvidenceBuffer,
) -> Result<SealRecord, SealError> {
    if raw_payload.is_empty() {
        return Err(SealError::EmptyPayload);
    }
    if raw_payload.len() > MAX_EVIDENCE_BYTES {
        return Err(SealError::PayloadTooLarge);
    }

    let mime = input.declared_mime_type.clone();
    let (sanitized, sha256) = tokio::task::spawn_blocking(move || {
        // `raw_payload` (Zeroizing) is moved in and zeroed when this closure returns or unwinds.
        let clean = Zeroizing::new(disarm_and_reconstruct(&mime, &raw_payload)?);
        drop(raw_payload);
        let digest: [u8; 32] = Sha256::digest(clean.as_slice()).into();
        Ok::<_, SealError>((clean, digest))
    })
    .await
    .map_err(|e| SealError::TaskJoin(e.to_string()))??;

    let sha256_hex = hex::encode(sha256);
    let segment = crate::ids::key_segment(&input.complaint_ref);
    let evidence_key = format!("worm/evidence/{segment}/{}/{sha256_hex}.bin", input.evidence_id);
    let record_key = seal_record_key(&evidence_key);
    let cert_key = format!("worm/s106b-certs/{segment}/{}/{sha256_hex}.pdf", input.evidence_id);

    // Idempotent replay: an earlier attempt already committed this exact seal.
    if let Some(existing) = load_record(deps, &record_key).await? {
        existing
            .verify_signatures(deps.keyring)
            .map_err(|e| SealError::CorruptRecord(format!("committed seal fails verification: {e}")))?;
        if existing.sha256_digest != sha256_hex || existing.evidence_id != input.evidence_id {
            return Err(SealError::CorruptRecord("committed seal does not match payload".into()));
        }
        ensure_certificate(deps, &existing).await?;
        return Ok(existing);
    }

    let sanitized_len = i64::try_from(sanitized.len()).unwrap_or(i64::MAX);
    s3_worm::put_worm_object_idempotent(
        deps.s3,
        deps.bucket,
        &evidence_key,
        sanitized.to_vec(),
        stored_content_type(&input.declared_mime_type),
        &sha256_hex,
        "Kenya-Evidence-Act-Cap80-s106B",
    )
    .await?;
    drop(sanitized);

    let (token_b64, gen_time) = match deps.tsa_url {
        Some(url) => {
            let tok = rfc3161::timestamp(deps.http, url, &sha256).await?;
            (B64.encode(&tok.der), tok.gen_time)
        }
        None => (String::new(), String::new()),
    };

    let mut record = SealRecord {
        version: 1,
        key_id: deps.keyring.key_id().to_string(),
        evidence_id: input.evidence_id,
        complaint_ref: input.complaint_ref,
        stored_content_type: stored_content_type(&input.declared_mime_type).to_string(),
        declared_mime_type: input.declared_mime_type,
        original_filename: input.original_filename,
        uploader_sub: input.uploader_sub,
        intake_channel: input.intake_channel,
        is_physical_original_returned: input.is_physical_original_returned,
        physical_exhibit_bag_barcode: input.physical_exhibit_bag_barcode,
        sha256_digest: sha256_hex,
        sanitized_byte_size: sanitized_len,
        sealed_at_utc: chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Millis, true),
        rfc3161_token_b64: token_b64,
        rfc3161_gen_time: gen_time,
        evidence_worm_key: evidence_key,
        certificate_worm_key: cert_key,
        ed25519_sig_hex: String::new(),
        mldsa65_sig_hex: String::new(),
    };
    let sig = deps.keyring.sign(SEAL_CTX, &record.statement())?;
    record.ed25519_sig_hex = hex::encode(sig.ed25519);
    record.mldsa65_sig_hex = hex::encode(&sig.mldsa65);

    let record_json = serde_json::to_vec_pretty(&record).map_err(|e| SealError::CorruptRecord(e.to_string()))?;
    let record_digest = hex::encode(Sha256::digest(&record_json));
    let created = s3_worm::put_worm_object_if_absent(
        deps.s3,
        deps.bucket,
        &record_key,
        record_json,
        "application/json",
        &record_digest,
        "Kenya-Evidence-Act-Cap80-s106B-seal",
    )
    .await?;
    let committed = if created {
        record
    } else {
        // A concurrent identical upload won the commit; adopt its record for consistency.
        load_record(deps, &record_key)
            .await?
            .ok_or_else(|| SealError::CorruptRecord("commit race lost but record unreadable".into()))?
    };
    ensure_certificate(deps, &committed).await?;
    Ok(committed)
}

pub struct VerificationOutcome {
    pub actual_sha256: String,
    pub failure: Option<&'static str>,
    pub record: Option<SealRecord>,
    /// The verified object bytes (zeroed on drop); callers that only need the verdict drop it.
    pub bytes: Zeroizing<Vec<u8>>,
}

/// Verifies a stored evidence object against its committed seal record (M-02, M-04).
pub async fn verify_sealed_evidence(
    deps: &SealDeps<'_>,
    evidence_key: &str,
    expected_sha256: &str,
    caller_mldsa_sig: &[u8],
) -> Result<VerificationOutcome, SealError> {
    let bytes = Zeroizing::new(
        s3_worm::get_worm_object_bounded(deps.s3, deps.bucket, evidence_key, MAX_SANITIZED_BYTES).await?,
    );
    let actual = hex::encode(Sha256::digest(bytes.as_slice()));
    let fail = |code: &'static str, record: Option<SealRecord>| VerificationOutcome {
        actual_sha256: actual.clone(),
        failure: Some(code),
        record,
        bytes: Zeroizing::new(Vec::new()),
    };
    if !expected_sha256.eq_ignore_ascii_case(&actual) {
        return Ok(fail("ERR_EVIDENCE_DIGEST_MISMATCH", None));
    }
    let Some(record) = load_record(deps, &seal_record_key(evidence_key)).await? else {
        return Ok(fail("ERR_SEAL_RECORD_MISSING", None));
    };
    if record.evidence_worm_key != evidence_key || record.sha256_digest != actual {
        return Ok(fail("ERR_EVIDENCE_DIGEST_MISMATCH", Some(record)));
    }
    match record.verify_signatures(deps.keyring) {
        Ok(()) => {}
        Err(VerifyError::UnknownKey) => return Ok(fail("ERR_UNKNOWN_SIGNING_KEY", Some(record))),
        Err(VerifyError::Ed25519Invalid) => return Ok(fail("ERR_EVIDENCE_CLASSICAL_SIGNATURE_INVALID", Some(record))),
        Err(VerifyError::MlDsaInvalid) => return Ok(fail("ERR_EVIDENCE_PQC_SIGNATURE_INVALID", Some(record))),
    }
    if !caller_mldsa_sig.is_empty() && caller_mldsa_sig != record.mldsa65_sig().as_slice() {
        return Ok(fail("ERR_EVIDENCE_PQC_SIGNATURE_INVALID", Some(record)));
    }
    Ok(VerificationOutcome { actual_sha256: actual, failure: None, record: Some(record), bytes })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample(keyring: &VaultKeyring) -> SealRecord {
        let mut r = SealRecord {
            version: 1,
            key_id: keyring.key_id().to_string(),
            evidence_id: "ev-1".into(),
            complaint_ref: "ACC/2026/00417".into(),
            declared_mime_type: "image/jpeg".into(),
            stored_content_type: "image/png".into(),
            original_filename: "mpesa.jpg".into(),
            uploader_sub: "clerk_nairobi".into(),
            intake_channel: "WALK_IN".into(),
            is_physical_original_returned: true,
            physical_exhibit_bag_barcode: String::new(),
            sha256_digest: "ab".repeat(32),
            sanitized_byte_size: 10,
            sealed_at_utc: "2026-12-04T09:00:00.000Z".into(),
            rfc3161_token_b64: String::new(),
            rfc3161_gen_time: String::new(),
            evidence_worm_key: "worm/evidence/ACC_2026_00417/ev-1/x.bin".into(),
            certificate_worm_key: "worm/s106b-certs/ACC_2026_00417/ev-1/x.pdf".into(),
            ed25519_sig_hex: String::new(),
            mldsa65_sig_hex: String::new(),
        };
        let sig = keyring.sign(SEAL_CTX, &r.statement()).expect("sign");
        r.ed25519_sig_hex = hex::encode(sig.ed25519);
        r.mldsa65_sig_hex = hex::encode(sig.mldsa65);
        r
    }

    #[test]
    fn signer_and_verifier_agree_and_detect_tampering() {
        let k = VaultKeyring::from_seeds(&[1; 32], &[2; 32], false);
        let r = sample(&k);
        r.verify_signatures(&k).expect("intact seal verifies");
        let json = serde_json::to_vec(&r).expect("json");
        let back: SealRecord = serde_json::from_slice(&json).expect("parse");
        back.verify_signatures(&k).expect("round-tripped seal verifies");
        let mut tampered = r.clone();
        tampered.sha256_digest = "cd".repeat(32);
        assert!(tampered.verify_signatures(&k).is_err());
    }

    #[test]
    fn certificate_rendering_is_deterministic() {
        let k = VaultKeyring::from_seeds(&[1; 32], &[2; 32], false);
        let r = sample(&k);
        let a = render_certificate(&r).expect("pdf");
        let b = render_certificate(&r).expect("pdf");
        assert_eq!(a, b, "retry must hit the same content-addressed object");
        assert!(a.starts_with(b"%PDF-"));
    }
}
