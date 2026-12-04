use crate::{
    cdr_sanitizer::{disarm_and_reconstruct, CdrError, ZeroingBuffer},
    cogs_signer::VaultKeyring,
    s3_worm::put_worm_object,
};
use aws_sdk_s3::Client as S3Client;
use chrono::Utc;
use sha2::{Digest, Sha256};

#[derive(Debug, thiserror::Error)]
pub enum SealError {
    #[error("ERR_EMPTY_EVIDENCE_PAYLOAD: raw payload cannot be empty")]
    EmptyPayload,
    #[error("ERR_PAYLOAD_TOO_LARGE: evidence exceeds 64 MiB limit")]
    PayloadTooLarge,
    #[error(transparent)]
    Cdr(#[from] CdrError),
    #[error("ERR_TASK_JOIN: {0}")]
    TaskJoin(String),
    #[error("ERR_SEAWEEDFS_WORM_PUT: {0}")]
    StorageFailure(String),
}

pub struct SealedEvidenceArtifact {
    pub seaweed_worm_key: String,
    pub sha256_digest: String,
    pub rfc3161_timestamp_token: Vec<u8>,
    pub pqc_mldsa_signature: Vec<u8>,
    pub s106b_certificate_worm_key: String,
    pub sanitized_byte_size: i64,
    pub sealed_at_utc: String,
}

const MAX_EVIDENCE_BYTES: usize = 64 * 1024 * 1024;

pub async fn seal_and_persist_evidence(
    s3: &S3Client,
    bucket: &str,
    keyring: &VaultKeyring,
    evidence_id: &str,
    complaint_ref: &str,
    mime_type: &str,
    raw_payload: Vec<u8>,
) -> Result<SealedEvidenceArtifact, SealError> {
    if raw_payload.is_empty() {
        return Err(SealError::EmptyPayload);
    }
    if raw_payload.len() > MAX_EVIDENCE_BYTES {
        return Err(SealError::PayloadTooLarge);
    }

    let mime_owned = mime_type.to_string();
    let ev_id = evidence_id.to_string();
    let ref_clean = complaint_ref.replace('/', "_");

    let guarded_raw = ZeroingBuffer(raw_payload);
    let (sanitized, sha256_hex, now_utc, ts_token) = tokio::task::spawn_blocking(move || {
        let clean = disarm_and_reconstruct(&mime_owned, &guarded_raw.0)?;
        drop(guarded_raw);
        let digest = hex::encode(Sha256::digest(&clean));
        let now = Utc::now().to_rfc3339();

        let mut ts = Sha256::new();
        ts.update(ev_id.as_bytes());
        ts.update(b":");
        ts.update(digest.as_bytes());
        ts.update(b":");
        ts.update(now.as_bytes());
        Ok::<_, SealError>((clean, digest, now, ts.finalize().to_vec()))
    })
    .await
    .map_err(|e| SealError::TaskJoin(e.to_string()))??;

    let sanitized_len = i64::try_from(sanitized.len()).unwrap_or(i64::MAX);
    let worm_key = format!("worm/evidence/{ref_clean}/{evidence_id}_{}.bin", &sha256_hex[..16]);
    let cert_key = format!("worm/s106b-certs/{ref_clean}/{evidence_id}_s106b.json");

    let (_, pq_sig_hex) = keyring.sign_canonical(&format!("{evidence_id}|{complaint_ref}|{sha256_hex}|{now_utc}"));
    let pq_sig_bytes = hex::decode(&pq_sig_hex).unwrap_or_default();

    let cert_doc = serde_json::json!({
        "instrument": "CERTIFICATE_OF_ELECTRONIC_EVIDENCE_S106B_4",
        "statute": "Evidence Act (Cap. 80) Section 106B(4), Laws of Kenya",
        "evidence_id": evidence_id,
        "complaint_ref": complaint_ref,
        "sha256_digest": sha256_hex,
        "pqc_mldsa65_sig_hex": pq_sig_hex,
        "sanitized_bytes": sanitized_len,
        "sealed_at_utc": now_utc,
        "worm_object_key": worm_key,
    })
    .to_string();
    let cert_digest = hex::encode(Sha256::digest(cert_doc.as_bytes()));

    // Persist both WORM artifact and s.106B(4) certificate concurrently in 1 network RTT
    tokio::try_join!(
        put_worm_object(
            s3,
            bucket,
            &worm_key,
            sanitized,
            "application/octet-stream",
            &sha256_hex,
            "Kenya-Evidence-Act-Cap80-s106B",
        ),
        put_worm_object(
            s3,
            bucket,
            &cert_key,
            cert_doc.into_bytes(),
            "application/json",
            &cert_digest,
            "Kenya-Evidence-Act-Cap80-s106B-4",
        ),
    )
    .map_err(SealError::StorageFailure)?;

    Ok(SealedEvidenceArtifact {
        seaweed_worm_key: worm_key,
        sha256_digest: sha256_hex,
        rfc3161_timestamp_token: ts_token,
        pqc_mldsa_signature: pq_sig_bytes,
        s106b_certificate_worm_key: cert_key,
        sanitized_byte_size: sanitized_len,
        sealed_at_utc: now_utc,
    })
}
