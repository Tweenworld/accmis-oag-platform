//! Hybrid Ed25519 + ML-DSA-65 Certificates of Good Standing (R08; M-19, M-20, M-21).
//!
//! Transport design for the hybrid signature: an ML-DSA-65 signature is 3,309 bytes, which
//! base45-encodes to ~4,960 characters — more than the largest QR code can hold (4,296
//! alphanumeric characters at version 40-L). It therefore cannot travel inside the QR.
//! Instead:
//! * the QR token carries the claims and the compact Ed25519 signature (offline-checkable);
//! * the full hybrid seal (Ed25519 + ML-DSA-65 over the same transcript, plus a hybrid binding
//!   of the transcript to the persisted PDF digest) is committed to WORM at a key derived from
//!   the token's `(serial, cogs_id)`;
//! * `VerifyCoGSQRToken` reports `cryptographic_signature_valid = true` only when BOTH the
//!   token's Ed25519 signature AND the stored ML-DSA-65 signature verify over the identical
//!   transcript. A compromised Ed25519 key alone can no longer mint a passing token.
//!
//! No `vault.proto` change is required: the request already identifies the certificate.

use crate::{
    canonical::Transcript,
    ids,
    keyring::VaultKeyring,
    pdf_render::{Block, PdfBuilder},
    s3_worm::{self, StorageError},
};
use aws_sdk_s3::Client as S3Client;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use tonic::Status;

pub const COGS_CTX: &[u8] = b"ACCMIS-COGS-CLAIM-v1";
pub const COGS_BINDING_CTX: &[u8] = b"ACCMIS-COGS-PDF-BINDING-v1";
const MAX_TOKEN_CHARS: usize = 4096;

/// Compact claim carried in the QR (CBOR, then base45).
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct CoGSClaim {
    pub v: u8,
    pub kid: String,
    pub cid: String,
    pub serial: String,
    pub p105: String,
    pub name: String,
    pub status: String,
    pub issued: String,
    pub expires: String,
    /// Ed25519 signature over [`CoGSClaim::statement`], hex.
    pub sig: String,
}

impl CoGSClaim {
    pub fn statement(&self) -> Vec<u8> {
        Transcript::new("ACCMIS-COGS-CLAIM")
            .field("v", [self.v])
            .field("kid", &self.kid)
            .field("cogs_id", &self.cid)
            .field("serial", &self.serial)
            .field("p105", &self.p105)
            .field("name", &self.name)
            .field("status", &self.status)
            .field("issued", &self.issued)
            .field("expires", &self.expires)
            .finish()
    }
}

/// Authoritative WORM record of a signed certificate.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct CoGSRecord {
    pub claim: CoGSClaim,
    pub law_firm_name: String,
    pub approved_by_counsel_name: String,
    pub mldsa65_sig_hex: String,
    pub pdf_worm_key: String,
    pub pdf_sha256: String,
    pub binding_ed25519_hex: String,
    pub binding_mldsa65_hex: String,
}

impl CoGSRecord {
    fn binding_statement(&self) -> Vec<u8> {
        Transcript::new("ACCMIS-COGS-PDF-BINDING")
            .field("claim_sha256", Sha256::digest(self.claim.statement()))
            .field("law_firm_name", &self.law_firm_name)
            .field("approved_by_counsel_name", &self.approved_by_counsel_name)
            .field("pdf_worm_key", &self.pdf_worm_key)
            .field("pdf_sha256", &self.pdf_sha256)
            .finish()
    }
}

pub struct CoGSRequest<'a> {
    pub cogs_id: &'a str,
    pub serial: &'a str,
    pub p105: &'a str,
    pub full_name: &'a str,
    pub law_firm_name: &'a str,
    pub approved_by_counsel_name: &'a str,
    pub issued_at_utc: &'a str,
    pub expires_at_utc: &'a str,
}

pub struct SignedCoGS {
    pub pdf_worm_key: String,
    pub pdf_sha256: String,
    pub qr_token: String,
    pub mldsa65_sig_hex: String,
}

fn record_key(serial: &str, cogs_id: &str) -> String {
    format!("worm/cogs/{serial}/{cogs_id}.seal.json")
}

pub fn encode_token(claim: &CoGSClaim) -> Result<String, String> {
    let mut cbor = Vec::with_capacity(320);
    ciborium::into_writer(claim, &mut cbor).map_err(|e| format!("ERR_CBOR_ENCODE: {e}"))?;
    Ok(base45::encode(&cbor))
}

pub fn decode_token(token: &str) -> Result<CoGSClaim, &'static str> {
    let token = token.trim();
    if token.is_empty() || token.len() > MAX_TOKEN_CHARS {
        return Err("ERR_COGS_TOKEN_SIZE");
    }
    let cbor = base45::decode(token).map_err(|_| "ERR_BASE45_DECODE")?;
    let claim: CoGSClaim = ciborium::from_reader(cbor.as_slice()).map_err(|_| "ERR_CBOR_DECODE")?;
    if claim.v != 1 {
        return Err("ERR_COGS_TOKEN_VERSION");
    }
    Ok(claim)
}

fn render_pdf(record: &CoGSRecord, qr_token: &str) -> Result<Vec<u8>, String> {
    let c = &record.claim;
    let created = chrono::DateTime::parse_from_rfc3339(&c.issued)
        .map(|d| d.with_timezone(&chrono::Utc))
        .map_err(|_| "ERR_INVALID_TIMESTAMP: issued".to_string())?;
    let mut pdf = PdfBuilder::new_at("Certificate of Good Standing", created);
    pdf.add_blocks(&[
        Block::Title("REPUBLIC OF KENYA - OFFICE OF THE ATTORNEY GENERAL".into()),
        Block::Heading("ADVOCATES COMPLAINTS COMMISSION".into()),
        Block::Heading("CERTIFICATE OF GOOD STANDING".into()),
        Block::Spacer,
        Block::Para(format!("Certificate serial: {}", c.serial)),
        Block::Para(format!("Advocate: {}", c.name)),
        Block::Para(format!("LSK roll number: {}", c.p105)),
        Block::Para(format!("Law firm: {}", record.law_firm_name)),
        Block::Para(format!("Standing: {}", c.status)),
        Block::Para(format!("Issued (UTC): {}   Expires (UTC): {}", c.issued, c.expires)),
        Block::Para(format!("Approved by: {}", record.approved_by_counsel_name)),
        Block::Spacer,
        Block::Para(
            "This certificate attests that, as at the date of issue, the Commission's records disclose no \
             enforced suspension, no overdue unanswered s.53 notice and no active prima facie charge against \
             the advocate named above. Verify the QR code at the ACCMIS public verifier."
                .into(),
        ),
        Block::Qr(qr_token.as_bytes().to_vec()),
        Block::Mono(format!("Key id: {}", c.kid)),
        Block::Mono(format!("Ed25519: {}", c.sig)),
        Block::Mono(format!("ML-DSA-65 (FIPS 204, ctx {}): {}", String::from_utf8_lossy(COGS_CTX), record.mldsa65_sig_hex)),
    ])
    .map_err(|e| e.to_string())?;
    pdf.finish(None).map(|(b, _)| b).map_err(|e| e.to_string())
}

async fn load_record(s3: &S3Client, bucket: &str, key: &str) -> Result<Option<CoGSRecord>, StorageError> {
    match s3_worm::get_worm_object_bounded(s3, bucket, key, 256 * 1024).await {
        Ok(bytes) => Ok(serde_json::from_slice(&bytes).ok()),
        Err(StorageError::NotFound(_)) => Ok(None),
        Err(e) => Err(e),
    }
}

pub async fn sign_and_persist(
    s3: &S3Client,
    bucket: &str,
    keyring: &VaultKeyring,
    req: CoGSRequest<'_>,
) -> Result<SignedCoGS, Status> {
    ids::opaque_id(req.cogs_id, "cogs_id")?;
    ids::cogs_serial(req.serial)?;
    ids::p105(req.p105)?;
    let issued = ids::utc_timestamp(req.issued_at_utc, "issued_at_utc")?;
    let expires = ids::utc_timestamp(req.expires_at_utc, "expires_at_utc")?;
    if expires <= issued {
        return Err(Status::invalid_argument("ERR_INVALID_VALIDITY_PERIOD"));
    }
    if req.full_name.trim().is_empty() || req.full_name.len() > 200 {
        return Err(Status::invalid_argument("ERR_INVALID_ADVOCATE_NAME"));
    }

    let mut claim = CoGSClaim {
        v: 1,
        kid: keyring.key_id().to_string(),
        cid: req.cogs_id.to_string(),
        serial: req.serial.to_string(),
        p105: req.p105.to_string(),
        name: req.full_name.trim().to_string(),
        status: "ACTIVE".to_string(),
        issued: req.issued_at_utc.to_string(),
        expires: req.expires_at_utc.to_string(),
        sig: String::new(),
    };
    let statement = claim.statement();
    let sig = keyring.sign(COGS_CTX, &statement).map_err(|e| Status::internal(e.to_string()))?;
    claim.sig = hex::encode(sig.ed25519);
    let token = encode_token(&claim).map_err(Status::internal)?;

    let mut record = CoGSRecord {
        claim,
        law_firm_name: req.law_firm_name.to_string(),
        approved_by_counsel_name: req.approved_by_counsel_name.to_string(),
        mldsa65_sig_hex: hex::encode(&sig.mldsa65),
        pdf_worm_key: String::new(),
        pdf_sha256: String::new(),
        binding_ed25519_hex: String::new(),
        binding_mldsa65_hex: String::new(),
    };

    let (rec, tok) = (record.clone(), token.clone());
    let pdf = tokio::task::spawn_blocking(move || render_pdf(&rec, &tok))
        .await
        .map_err(|e| Status::internal(e.to_string()))?
        .map_err(Status::internal)?;
    let pdf_sha256 = hex::encode(Sha256::digest(&pdf));
    record.pdf_worm_key = format!("worm/cogs/{}/{}/{pdf_sha256}.pdf", record.claim.serial, record.claim.cid);
    record.pdf_sha256 = pdf_sha256;
    s3_worm::put_worm_object_idempotent(
        s3,
        bucket,
        &record.pdf_worm_key,
        pdf,
        "application/pdf",
        &record.pdf_sha256,
        "Advocates-Act-Cap16-CoGS",
    )
    .await?;

    let binding = keyring
        .sign(COGS_BINDING_CTX, &record.binding_statement())
        .map_err(|e| Status::internal(e.to_string()))?;
    record.binding_ed25519_hex = hex::encode(binding.ed25519);
    record.binding_mldsa65_hex = hex::encode(&binding.mldsa65);

    let key = record_key(&record.claim.serial, &record.claim.cid);
    let json = serde_json::to_vec_pretty(&record).map_err(|e| Status::internal(e.to_string()))?;
    let digest = hex::encode(Sha256::digest(&json));
    let created = s3_worm::put_worm_object_if_absent(s3, bucket, &key, json, "application/json", &digest, "Advocates-Act-Cap16-CoGS-seal").await?;
    if !created {
        // Serial + cogs_id already sealed: return the committed certificate when it describes the
        // same advocate/validity, otherwise refuse to silently re-issue under the same serial.
        let existing = load_record(s3, bucket, &key)
            .await?
            .ok_or_else(|| Status::unavailable("ERR_COGS_RECORD_UNREADABLE"))?;
        let same = existing.claim.p105 == record.claim.p105
            && existing.claim.name == record.claim.name
            && existing.claim.issued == record.claim.issued
            && existing.claim.expires == record.claim.expires;
        if !same {
            return Err(Status::already_exists("ERR_COGS_SERIAL_ALREADY_ISSUED"));
        }
        let qr_token = encode_token(&existing.claim).map_err(Status::internal)?;
        return Ok(SignedCoGS {
            pdf_worm_key: existing.pdf_worm_key,
            pdf_sha256: existing.pdf_sha256,
            qr_token,
            mldsa65_sig_hex: existing.mldsa65_sig_hex,
        });
    }

    Ok(SignedCoGS {
        pdf_worm_key: record.pdf_worm_key,
        pdf_sha256: record.pdf_sha256,
        qr_token: token,
        mldsa65_sig_hex: record.mldsa65_sig_hex,
    })
}

/// Full hybrid verification. Returns the verified record or a stable failure code.
pub async fn verify_token(
    s3: &S3Client,
    bucket: &str,
    keyring: &VaultKeyring,
    token: &str,
) -> Result<CoGSRecord, &'static str> {
    let claim = decode_token(token)?;
    if ids::cogs_serial(&claim.serial).is_err() || ids::opaque_id(&claim.cid, "cid").is_err() {
        return Err("ERR_COGS_TOKEN_FIELDS");
    }
    let statement = claim.statement();
    let ed = hex::decode(&claim.sig).map_err(|_| "ERR_COGS_SIG_INVALID")?;
    keyring.verify_ed25519(&claim.kid, &statement, &ed).map_err(|_| "ERR_COGS_SIG_INVALID")?;

    let record = load_record(s3, bucket, &record_key(&claim.serial, &claim.cid))
        .await
        .map_err(|_| "ERR_COGS_RECORD_UNAVAILABLE")?
        .ok_or("ERR_COGS_RECORD_NOT_FOUND")?;
    if record.claim != claim {
        return Err("ERR_COGS_TOKEN_RECORD_MISMATCH");
    }
    let ml = hex::decode(&record.mldsa65_sig_hex).map_err(|_| "ERR_COGS_PQC_SIG_INVALID")?;
    keyring
        .verify_mldsa(&claim.kid, COGS_CTX, &statement, &ml)
        .map_err(|_| "ERR_COGS_PQC_SIG_INVALID")?;
    let bed = hex::decode(&record.binding_ed25519_hex).map_err(|_| "ERR_COGS_PDF_BINDING_INVALID")?;
    let bml = hex::decode(&record.binding_mldsa65_hex).map_err(|_| "ERR_COGS_PDF_BINDING_INVALID")?;
    keyring
        .verify_hybrid(&claim.kid, COGS_BINDING_CTX, &record.binding_statement(), &bed, &bml)
        .map_err(|_| "ERR_COGS_PDF_BINDING_INVALID")?;
    Ok(record)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn claim() -> CoGSClaim {
        CoGSClaim {
            v: 1,
            kid: "k".into(),
            cid: "c1".into(),
            serial: "COGS-2026-00097".into(),
            p105: "P.105/14820/19".into(),
            name: "Jane Wanjiku".into(),
            status: "ACTIVE".into(),
            issued: "2026-12-03T00:00:00Z".into(),
            expires: "2027-03-03T00:00:00Z".into(),
            sig: String::new(),
        }
    }

    #[test]
    fn token_roundtrip_fits_in_a_qr_code() {
        let k = VaultKeyring::from_seeds(&[3; 32], &[4; 32], false);
        let mut c = claim();
        c.kid = k.key_id().to_string();
        let sig = k.sign(COGS_CTX, &c.statement()).expect("sign");
        c.sig = hex::encode(sig.ed25519);
        let token = encode_token(&c).expect("encode");
        assert!(token.len() < 1500, "token must stay comfortably QR-encodable, got {}", token.len());
        qrcode::QrCode::new(token.as_bytes()).expect("fits in a QR code");
        let back = decode_token(&token).expect("decode");
        assert_eq!(back, c);
        k.verify_ed25519(&back.kid, &back.statement(), &hex::decode(&back.sig).expect("hex")).expect("ed25519");
    }

    #[test]
    fn mldsa_signature_cannot_fit_in_a_qr_code() {
        // Documents the transport decision above.
        let k = VaultKeyring::from_seeds(&[3; 32], &[4; 32], false);
        let sig = k.sign(COGS_CTX, b"x").expect("sign");
        assert!(qrcode::QrCode::new(base45::encode(&sig.mldsa65).as_bytes()).is_err());
    }

    #[test]
    fn moving_field_separators_breaks_the_signature() {
        let mut a = claim();
        a.serial = "A|B".into();
        a.p105 = "C".into();
        let mut b = claim();
        b.serial = "A".into();
        b.p105 = "B|C".into();
        assert_ne!(a.statement(), b.statement());
    }
}
