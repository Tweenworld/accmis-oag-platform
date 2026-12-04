//! E-Discovery subpoena bundles (R34; M-29) and ISO 14721 OAIS SIPs (R35; M-14).
//!
//! Neither operation may report success for an incomplete package:
//! * every submitted evidence item is resolved from WORM, its SHA-256 and hybrid s.106B seal
//!   are verified, and the bytes themselves are included (merged PDF pages / image pages in the
//!   bundle; original objects in the SIP) together with the s.106B certificate;
//! * submitted appendices (ledger, audit trail) must be valid JSON / UTF-8 and are included;
//! * any missing or mismatching artifact fails the whole request.

use crate::{
    canonical::Transcript,
    cdr_sanitizer,
    ids,
    keyring::VaultKeyring,
    pdf_render::{Block, PdfBuilder},
    s3_worm::{self, StorageError},
    sec106b_sealer::{self, SealDeps, SealRecord},
};
use aws_sdk_s3::primitives::ByteStream;
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::BTreeSet;
use std::io::{Read, Write};
use std::time::Duration;
use tar::{Builder, Header};
use tonic::Status;
use zeroize::Zeroizing;

pub const BUNDLE_CTX: &[u8] = b"ACCMIS-SUBPOENA-BUNDLE-v1";
pub const SIP_CTX: &[u8] = b"ACCMIS-OAIS-SIP-v1";
const MAX_ITEMS: usize = 500;
const MAX_BUNDLE_EVIDENCE_BYTES: usize = 512 * 1024 * 1024;
const MAX_SIP_BYTES: u64 = 4 * 1024 * 1024 * 1024;
const MAX_APPENDIX_BYTES: usize = 8 * 1024 * 1024;

pub struct EvidenceRef {
    pub evidence_id: String,
    pub exhibit_label: String,
    pub worm_key: String,
    pub sha256: String,
    pub certificate_worm_key: String,
}

struct ResolvedEvidence {
    item: EvidenceRef,
    record: SealRecord,
    bytes: Zeroizing<Vec<u8>>,
    certificate_pdf: Vec<u8>,
}

fn validate_item(item: &EvidenceRef) -> Result<(), Status> {
    ids::opaque_id(&item.evidence_id, "evidence_items.evidence_id")?;
    ids::sha256_hex(&item.sha256, "evidence_items.sha256_digest")?;
    if !sec106b_sealer::is_evidence_key(&item.worm_key) {
        return Err(Status::invalid_argument("ERR_INVALID_IDENTIFIER: evidence_items.seaweed_worm_key"));
    }
    if item.exhibit_label.chars().count() > 64 || item.exhibit_label.chars().any(char::is_control) {
        return Err(Status::invalid_argument("ERR_INVALID_IDENTIFIER: evidence_items.exhibit_label"));
    }
    Ok(())
}

/// Resolves and verifies one evidence item (digest + hybrid seal) and its certificate.
async fn resolve(deps: &SealDeps<'_>, item: EvidenceRef) -> Result<ResolvedEvidence, Status> {
    validate_item(&item)?;
    let outcome = sec106b_sealer::verify_sealed_evidence(deps, &item.worm_key, &item.sha256, &[])
        .await
        .map_err(Status::from)?;
    if let Some(code) = outcome.failure {
        return Err(Status::failed_precondition(format!("{code}: exhibit {}", item.evidence_id)));
    }
    let record = outcome.record.ok_or_else(|| Status::internal("verified seal without record"))?;
    if record.evidence_id != item.evidence_id {
        return Err(Status::failed_precondition(format!("ERR_EVIDENCE_ID_MISMATCH: {}", item.evidence_id)));
    }
    if !item.certificate_worm_key.is_empty() && item.certificate_worm_key != record.certificate_worm_key {
        return Err(Status::failed_precondition(format!("ERR_CERTIFICATE_KEY_MISMATCH: {}", item.evidence_id)));
    }
    let certificate_pdf =
        s3_worm::get_worm_object_bounded(deps.s3, deps.bucket, &record.certificate_worm_key, 8 * 1024 * 1024)
            .await
            .map_err(|e| match e {
                StorageError::NotFound(k) => Status::failed_precondition(format!("ERR_S106B_CERTIFICATE_MISSING: {k}")),
                other => other.into(),
            })?;
    Ok(ResolvedEvidence { item, record, bytes: outcome.bytes, certificate_pdf })
}

fn appendix_json(raw: &[u8], name: &str) -> Result<Option<String>, Status> {
    if raw.is_empty() {
        return Ok(None);
    }
    if raw.len() > MAX_APPENDIX_BYTES {
        return Err(Status::invalid_argument(format!("ERR_APPENDIX_TOO_LARGE: {name}")));
    }
    let v: Value = serde_json::from_slice(raw).map_err(|_| Status::invalid_argument(format!("ERR_APPENDIX_NOT_JSON: {name}")))?;
    serde_json::to_string_pretty(&v).map(Some).map_err(|e| Status::internal(e.to_string()))
}

pub struct SubpoenaRequest<'a> {
    pub subpoena_reference: &'a str,
    pub requesting_authority: &'a str,
    pub requester_sub: &'a str,
    pub approver_sub: &'a str,
    pub approval_jti: &'a str,
    pub bates_prefix: &'a str,
    pub complaint_refs: &'a [String],
    pub approved_evidence_ids: Option<&'a BTreeSet<String>>,
    pub evidence: Vec<EvidenceRef>,
    pub ledger_appendix_json: &'a [u8],
    pub audit_trail_appendix_json: &'a [u8],
}

pub struct SubpoenaBundleArtifact {
    pub bundle_worm_key: String,
    pub bundle_sha256_digest: String,
    pub bundle_pqc_mldsa_signature: Vec<u8>,
    pub total_bates_pages: i32,
    pub first_bates_stamp: String,
    pub last_bates_stamp: String,
}

pub async fn build_and_persist_subpoena_bundle(
    deps: &SealDeps<'_>,
    req: SubpoenaRequest<'_>,
) -> Result<SubpoenaBundleArtifact, Status> {
    let prefix = if req.bates_prefix.trim().is_empty() { "ACC-SUB" } else { req.bates_prefix.trim() };
    ids::bates_prefix(prefix)?;
    if req.evidence.len() > MAX_ITEMS {
        return Err(Status::invalid_argument("ERR_TOO_MANY_EXHIBITS"));
    }
    for r in req.complaint_refs {
        ids::case_ref(r, "complaint_refs")?;
    }
    let ledger = appendix_json(req.ledger_appendix_json, "ledger_appendix_json")?;
    let audit = appendix_json(req.audit_trail_appendix_json, "audit_trail_appendix_json")?;

    // Scope: exhibits must be exactly the approved evidence ids, or belong to approved complaints.
    if let Some(approved) = req.approved_evidence_ids {
        let requested: BTreeSet<String> = req.evidence.iter().map(|e| e.evidence_id.clone()).collect();
        if &requested != approved {
            return Err(Status::permission_denied("ERR_DUAL_CUSTODY_REQUIRED: exhibits differ from the approved evidence_ids"));
        }
    }
    let mut resolved = Vec::with_capacity(req.evidence.len());
    let mut total = 0usize;
    for item in req.evidence {
        let r = resolve(deps, item).await?;
        if req.approved_evidence_ids.is_none() && !req.complaint_refs.contains(&r.record.complaint_ref) {
            return Err(Status::permission_denied(format!(
                "ERR_DUAL_CUSTODY_REQUIRED: exhibit {} is sealed under {}, outside the approved complaints",
                r.item.evidence_id, r.record.complaint_ref
            )));
        }
        total = total.saturating_add(r.bytes.len());
        if total > MAX_BUNDLE_EVIDENCE_BYTES {
            return Err(Status::resource_exhausted("ERR_BUNDLE_TOO_LARGE: split the production into volumes"));
        }
        resolved.push(r);
    }

    let header = json!({
        "subpoena_reference": req.subpoena_reference,
        "requesting_authority": req.requesting_authority,
        "requester_sub": req.requester_sub,
        "approver_sub": req.approver_sub,
        "approval_jti": req.approval_jti,
    });
    let pfx = prefix.to_string();
    let complaint_refs = req.complaint_refs.to_vec();
    let (pdf, pages, manifest) = tokio::task::spawn_blocking(move || {
        compose_bundle(&header, &complaint_refs, &resolved, ledger.as_deref(), audit.as_deref(), &pfx)
    })
    .await
    .map_err(|e| Status::internal(e.to_string()))??;

    let sha256_hex = hex::encode(Sha256::digest(&pdf));
    let first = format!("{prefix}-{:06}", 1);
    let last = format!("{prefix}-{pages:06}");
    let worm_key = format!(
        "worm/ediscovery/{}/{sha256_hex}.pdf",
        ids::key_segment(req.subpoena_reference).replace(' ', "_")
    );
    let statement = Transcript::new("ACCMIS-SUBPOENA-BUNDLE")
        .field("subpoena_reference", req.subpoena_reference)
        .field("requesting_authority", req.requesting_authority)
        .field("requester_sub", req.requester_sub)
        .field("approver_sub", req.approver_sub)
        .field("approval_jti", req.approval_jti)
        .field("bundle_worm_key", &worm_key)
        .field("bundle_sha256", &sha256_hex)
        .field("first_bates", &first)
        .field("last_bates", &last)
        .field("manifest_sha256", Sha256::digest(manifest.to_string().as_bytes()))
        .finish();
    let sig = deps.keyring.sign(BUNDLE_CTX, &statement).map_err(|e| Status::internal(e.to_string()))?;

    s3_worm::put_worm_object_idempotent(deps.s3, deps.bucket, &worm_key, pdf, "application/pdf", &sha256_hex, "Kenya-EDiscovery-DualCustody-Subpoena")
        .await?;
    let seal = json!({
        "statement_version": 1, "key_id": sig.key_id, "manifest": manifest,
        "bundle_worm_key": worm_key, "bundle_sha256": sha256_hex, "first_bates": first, "last_bates": last,
        "ed25519_sig_hex": hex::encode(sig.ed25519), "mldsa65_sig_hex": hex::encode(&sig.mldsa65),
    });
    let seal_bytes = serde_json::to_vec_pretty(&seal).map_err(|e| Status::internal(e.to_string()))?;
    let seal_digest = hex::encode(Sha256::digest(&seal_bytes));
    s3_worm::put_worm_object_if_absent(deps.s3, deps.bucket, &format!("{worm_key}.seal.json"), seal_bytes, "application/json", &seal_digest, "Kenya-EDiscovery-DualCustody-Subpoena-seal")
        .await?;

    Ok(SubpoenaBundleArtifact {
        bundle_worm_key: worm_key,
        bundle_sha256_digest: sha256_hex,
        bundle_pqc_mldsa_signature: sig.mldsa65,
        total_bates_pages: i32::try_from(pages).unwrap_or(i32::MAX),
        first_bates_stamp: first,
        last_bates_stamp: last,
    })
}

fn compose_bundle(
    header: &Value,
    complaint_refs: &[String],
    resolved: &[ResolvedEvidence],
    ledger: Option<&str>,
    audit: Option<&str>,
    prefix: &str,
) -> Result<(Vec<u8>, u32, Value), Status> {
    let pdf_err = |e: crate::pdf_render::PdfError| Status::internal(e.to_string());
    let s = |k: &str| header[k].as_str().unwrap_or_default().to_string();
    let mut b = PdfBuilder::new("OAG/ACC E-Discovery Production");
    let mut cover = vec![
        Block::Title("OAG / ADVOCATES COMPLAINTS COMMISSION - E-DISCOVERY PRODUCTION".into()),
        Block::Para(format!("Subpoena / production order: {}", s("subpoena_reference"))),
        Block::Para(format!("Requesting authority: {}", s("requesting_authority"))),
        Block::Para(format!("Dual custody: requested by {} ; approved by {} (approval {})", s("requester_sub"), s("approver_sub"), s("approval_jti"))),
        Block::Para(format!("Complaint files: {}", complaint_refs.join(", "))),
        Block::Spacer,
        Block::Heading(format!("Exhibit index ({} exhibits)", resolved.len())),
    ];
    let mut manifest_items = Vec::with_capacity(resolved.len());
    for (i, r) in resolved.iter().enumerate() {
        let label = if r.item.exhibit_label.is_empty() { format!("EXHIBIT {}", i + 1) } else { r.item.exhibit_label.clone() };
        cover.push(Block::Mono(format!(
            "{label} | {} | sealed {} under {} | key {}",
            r.record.evidence_id, r.record.sealed_at_utc, r.record.complaint_ref, r.record.key_id
        )));
        cover.push(Block::Mono(format!("    SHA-256 {}", r.record.sha256_digest)));
        manifest_items.push(json!({
            "exhibit_label": label, "evidence_id": r.record.evidence_id, "sha256": r.record.sha256_digest,
            "complaint_ref": r.record.complaint_ref, "seal_key_id": r.record.key_id,
            "certificate_worm_key": r.record.certificate_worm_key,
        }));
    }
    let digest_or_none = |a: Option<&str>| a.map(|t| hex::encode(Sha256::digest(t.as_bytes()))).unwrap_or_else(|| "not supplied".into());
    cover.push(Block::Spacer);
    cover.push(Block::Mono(format!("Appendix A (recovery ledger) SHA-256: {}", digest_or_none(ledger))));
    cover.push(Block::Mono(format!("Appendix B (audit trail) SHA-256: {}", digest_or_none(audit))));
    b.add_blocks(&cover).map_err(pdf_err)?;

    for (i, r) in resolved.iter().enumerate() {
        let label = manifest_items[i]["exhibit_label"].as_str().unwrap_or_default().to_string();
        b.add_blocks(&[
            Block::Title(label),
            Block::Para(format!("Evidence {} - {} - sealed {}", r.record.evidence_id, r.record.stored_content_type, r.record.sealed_at_utc)),
            Block::Mono(format!("SHA-256 {}", r.record.sha256_digest)),
        ])
        .map_err(pdf_err)?;
        if r.bytes.starts_with(b"%PDF-") {
            b.append_pdf(&r.bytes).map_err(|e| Status::failed_precondition(format!("{e}: exhibit {}", r.record.evidence_id)))?;
        } else {
            let img = cdr_sanitizer::decode_image_limited(&r.bytes)
                .map_err(|e| Status::failed_precondition(format!("{e}: exhibit {}", r.record.evidence_id)))?;
            b.append_raster(&img).map_err(pdf_err)?;
        }
        b.append_pdf(&r.certificate_pdf)
            .map_err(|e| Status::failed_precondition(format!("{e}: certificate of {}", r.record.evidence_id)))?;
    }
    for (title, body) in [("APPENDIX A - RECOVERY LEDGER", ledger), ("APPENDIX B - MERKLE AUDIT TRAIL", audit)] {
        if let Some(text) = body {
            b.add_blocks(&[Block::Title(title.into()), Block::Mono(text.to_string())]).map_err(pdf_err)?;
        }
    }
    let (bytes, pages) = b.finish(Some((prefix, 1))).map_err(pdf_err)?;
    let manifest = json!({ "exhibits": manifest_items, "pages": pages });
    Ok((bytes, pages, manifest))
}

// ---------------------------------------------------------------------------------------------
// OAIS SIP
// ---------------------------------------------------------------------------------------------

const SCHEMA_README: &str = "ACCMIS ISO 14721 OAIS SUBMISSION INFORMATION PACKAGE (format v2)\n\
\n\
manifest.json              Package description, file inventory with SHA-256 fixity, evidence index.\n\
manifest-sha256.txt        Plain fixity list: '<sha256>  <path>' per line (BagIt style).\n\
metadata/preservation.jsonld  JSON-LD preservation description supplied by the control plane.\n\
metadata/recovery_ledger.csv  UTF-8 CSV of the non-custodial recovery ledger.\n\
metadata/audit_trail.csv      UTF-8 CSV of the hash-chained audit log.\n\
objects/<evidence_id>/<sha256>.pdf|.png  Sanitized evidence exactly as sealed in WORM.\n\
objects/<evidence_id>/seal.json            s.106B seal record: signed fields, RFC 3161 token (base64 DER),\n\
                                           Ed25519 + FIPS 204 ML-DSA-65 signatures over the v1 transcript.\n\
objects/<evidence_id>/s106b_certificate.pdf  Human-readable Evidence Act s.106B(4) certificate.\n\
\n\
Seal transcript v1: u32be-length-prefixed domain 'ACCMIS-S106B-SEAL' followed by (name, value)\n\
pairs, each u32be-length-prefixed, in the order of the fields of seal.json (signatures excluded).\n\
ML-DSA-65 context string: 'ACCMIS-S106B-SEAL-v1'.\n";

struct TempFile(std::path::PathBuf);
impl Drop for TempFile {
    fn drop(&mut self) {
        let _ = std::fs::remove_file(&self.0);
    }
}

struct SipWriter {
    builder: Builder<std::fs::File>,
    inventory: Vec<Value>,
    fixity: String,
    size: u64,
}

impl SipWriter {
    fn add(&mut self, path: &str, data: &[u8], role: &str) -> Result<(), Status> {
        let mut header = Header::new_gnu();
        header.set_size(data.len() as u64);
        header.set_mode(0o444);
        header.set_mtime(0);
        header.set_cksum();
        self.builder
            .append_data(&mut header, path, data)
            .map_err(|e| Status::internal(format!("ERR_SIP_WRITE: {e}")))?;
        let digest = hex::encode(Sha256::digest(data));
        self.fixity.push_str(&format!("{digest}  {path}\n"));
        self.inventory.push(json!({ "path": path, "sha256": digest, "bytes": data.len(), "role": role }));
        self.size = self.size.saturating_add(data.len() as u64 + 1024);
        if self.size > MAX_SIP_BYTES {
            return Err(Status::resource_exhausted("ERR_SIP_TOO_LARGE"));
        }
        Ok(())
    }
}

pub struct SipRequest<'a> {
    pub complaint_id: &'a str,
    pub acc_ref_number: &'a str,
    pub preservation_jsonld: Vec<u8>,
    pub ledger_csv: Vec<u8>,
    pub audit_csv: Vec<u8>,
    pub evidence: Vec<EvidenceRef>,
}

pub struct SipArtifact {
    pub worm_key: String,
    pub sha256: String,
    pub size: u64,
    pub mldsa65_sig: Vec<u8>,
}

pub async fn build_and_persist_oais_sip(
    deps: &SealDeps<'_>,
    keyring: &VaultKeyring,
    req: SipRequest<'_>,
) -> Result<SipArtifact, Status> {
    ids::opaque_id(req.complaint_id, "complaint_id")?;
    ids::case_ref(req.acc_ref_number, "acc_ref_number")?;
    if req.evidence.len() > MAX_ITEMS {
        return Err(Status::invalid_argument("ERR_TOO_MANY_EXHIBITS"));
    }
    for (name, data) in [("ledger_csv_utf8", &req.ledger_csv), ("audit_csv_utf8", &req.audit_csv)] {
        std::str::from_utf8(data).map_err(|_| Status::invalid_argument(format!("ERR_NOT_UTF8: {name}")))?;
    }
    if !req.preservation_jsonld.is_empty() {
        serde_json::from_slice::<Value>(&req.preservation_jsonld)
            .map_err(|_| Status::invalid_argument("ERR_NOT_JSON: jsonld_preservation_manifest"))?;
    }

    let tmp = TempFile(std::env::temp_dir().join(format!("accmis-sip-{}.tar", uuid::Uuid::now_v7())));
    let file = std::fs::File::create(&tmp.0).map_err(|e| Status::internal(format!("ERR_SIP_TEMP: {e}")))?;
    let mut w = SipWriter { builder: Builder::new(file), inventory: Vec::new(), fixity: String::new(), size: 0 };
    w.add("schema/README.txt", SCHEMA_README.as_bytes(), "schema-documentation")?;
    w.add("metadata/preservation.jsonld", &req.preservation_jsonld, "preservation-description")?;
    w.add("metadata/recovery_ledger.csv", &req.ledger_csv, "recovery-ledger")?;
    w.add("metadata/audit_trail.csv", &req.audit_csv, "audit-trail")?;

    let mut evidence_index = Vec::with_capacity(req.evidence.len());
    for item in req.evidence {
        // Items are resolved one at a time so peak memory is one exhibit, not the whole case.
        let r = resolve(deps, item).await?;
        let ext = if r.record.stored_content_type == "application/pdf" { "pdf" } else { "png" };
        let dir = format!("objects/{}", r.record.evidence_id);
        let record_json = serde_json::to_vec_pretty(&r.record).map_err(|e| Status::internal(e.to_string()))?;
        let mut moved = w;
        let (back, res) = tokio::task::spawn_blocking(move || {
            let res = moved
                .add(&format!("{dir}/{}.{ext}", r.record.sha256_digest), &r.bytes, "evidence")
                .and_then(|()| moved.add(&format!("{dir}/seal.json"), &record_json, "s106b-seal-record"))
                .and_then(|()| moved.add(&format!("{dir}/s106b_certificate.pdf"), &r.certificate_pdf, "s106b-certificate"));
            (moved, res.map(|()| r))
        })
        .await
        .map_err(|e| Status::internal(e.to_string()))?;
        w = back;
        let r = res?;
        evidence_index.push(json!({
            "evidence_id": r.record.evidence_id, "exhibit_label": r.item.exhibit_label,
            "sealed_complaint_ref": r.record.complaint_ref, "sha256": r.record.sha256_digest,
            "sealed_at_utc": r.record.sealed_at_utc, "seal_key_id": r.record.key_id,
            "rfc3161_timestamped": !r.record.rfc3161_token_b64.is_empty(),
        }));
    }

    let manifest = json!({
        "standard": "ISO-14721:2012-OAIS",
        "package_type": "SIP",
        "format_version": 2,
        "complaint_id": req.complaint_id,
        "acc_ref_number": req.acc_ref_number,
        "packaged_at_utc": chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Secs, true),
        "evidence": evidence_index,
        "files": std::mem::take(&mut w.inventory),
    });
    let manifest_bytes = serde_json::to_vec_pretty(&manifest).map_err(|e| Status::internal(e.to_string()))?;
    let mut w2 = w;
    let (tmp, sha256_hex, size) = tokio::task::spawn_blocking(move || -> Result<(TempFile, String, u64), Status> {
        w2.add("manifest.json", &manifest_bytes, "package-manifest")?;
        // The fixity list covers every payload file including manifest.json (but not itself).
        let fixity = std::mem::take(&mut w2.fixity);
        w2.add("manifest-sha256.txt", fixity.as_bytes(), "fixity")?;
        let mut file = w2.builder.into_inner().map_err(|e| Status::internal(format!("ERR_SIP_FINISH: {e}")))?;
        file.flush().map_err(|e| Status::internal(e.to_string()))?;
        drop(file);
        let (h, n) = hash_file(&tmp.0)?;
        Ok((tmp, h, n))
    })
    .await
    .map_err(|e| Status::internal(e.to_string()))??;

    let worm_key = format!("worm/oais-2050/{}/{sha256_hex}.sip.tar", ids::key_segment(req.acc_ref_number));
    let body = ByteStream::from_path(&tmp.0).await.map_err(|e| Status::internal(format!("ERR_SIP_READ: {e}")))?;
    // Allow ~10 MB/s plus a fixed allowance for large archives.
    let timeout = Duration::from_secs(30 + size / (10 * 1024 * 1024));
    match s3_worm::head_worm_object_sha256(deps.s3, deps.bucket, &worm_key).await? {
        Some(existing) if existing == sha256_hex => {}
        Some(_) => return Err(StorageError::Conflict(worm_key).into()),
        None => {
            s3_worm::put_worm_stream(deps.s3, deps.bucket, &worm_key, body, "application/x-tar", &sha256_hex, "ISO-14721-OAIS-2050-Archive", timeout)
                .await?
        }
    }
    drop(tmp);

    let statement = Transcript::new("ACCMIS-OAIS-SIP")
        .field("complaint_id", req.complaint_id)
        .field("acc_ref_number", req.acc_ref_number)
        .field("sip_worm_key", &worm_key)
        .field("sip_sha256", &sha256_hex)
        .field("sip_bytes", size.to_string())
        .finish();
    let sig = keyring.sign(SIP_CTX, &statement).map_err(|e| Status::internal(e.to_string()))?;
    Ok(SipArtifact { worm_key, sha256: sha256_hex, size, mldsa65_sig: sig.mldsa65 })
}

fn hash_file(path: &std::path::Path) -> Result<(String, u64), Status> {
    let mut f = std::fs::File::open(path).map_err(|e| Status::internal(e.to_string()))?;
    let mut h = Sha256::new();
    let mut buf = vec![0u8; 1024 * 1024];
    let mut n = 0u64;
    loop {
        let r = f.read(&mut buf).map_err(|e| Status::internal(e.to_string()))?;
        if r == 0 {
            break;
        }
        h.update(&buf[..r]);
        n += r as u64;
    }
    Ok((hex::encode(h.finalize()), n))
}
