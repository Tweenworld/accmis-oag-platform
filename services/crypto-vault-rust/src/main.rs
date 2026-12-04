#![forbid(unsafe_code)]

mod cdr_sanitizer;
mod cogs_signer;
mod dlp_watermark;
mod oais_packager;
mod privacy_scrubber;
mod s3_worm;
mod sec106b_sealer;
mod tile_cache;

#[allow(clippy::doc_lazy_continuation)]
pub mod vaultpb {
    tonic::include_proto!("accmis.vault.v1");
}

use aws_config::BehaviorVersion;
use aws_sdk_s3::{config::Region, Client as S3Client};
use cogs_signer::VaultKeyring;
use sha2::{Digest, Sha256};
use std::{net::SocketAddr, sync::Arc, time::Duration};
use tile_cache::DecodedDocCache;
use tonic::{transport::Server, Request, Response, Status, Streaming};
use tracing::{info, Level};
use vaultpb::{
    seal_evidence_request::Payload as SealPayload,
    sovereign_vault_service_server::{SovereignVaultService, SovereignVaultServiceServer},
    ComputeAuditMerkleHashRequest, ComputeAuditMerkleHashResponse, ExportSubpoenaBundleRequest,
    ExportSubpoenaBundleResponse, PackageOaisArchiveRequest, PackageOaisArchiveResponse,
    RedactWhistleblowerRequest, RedactWhistleblowerResponse, RenderWatermarkedTileRequest,
    RenderWatermarkedTileResponse, ScrubAggregateMetricsRequest, ScrubAggregateMetricsResponse,
    SealEvidenceRequest, SealEvidenceResponse, SignCoGsCertificateRequest,
    SignCoGsCertificateResponse, VerifyCoGsqrTokenRequest, VerifyCoGsqrTokenResponse,
    VerifyEvidenceIntegrityRequest, VerifyEvidenceIntegrityResponse,
};

const MAX_STREAM_BYTES: usize = 64 * 1024 * 1024;

struct VaultServiceImpl {
    s3: S3Client,
    bucket: String,
    keyring: Arc<VaultKeyring>,
    doc_cache: Arc<DecodedDocCache>,
}

#[tonic::async_trait]
impl SovereignVaultService for VaultServiceImpl {
    async fn seal_evidence(
        &self,
        request: Request<Streaming<SealEvidenceRequest>>,
    ) -> Result<Response<SealEvidenceResponse>, Status> {
        let mut stream = request.into_inner();
        let mut evidence_id = String::new();
        let mut complaint_ref = String::new();
        let mut mime_type = String::new();
        let mut declared_size: i64 = 0;
        let mut payload: Option<Vec<u8>> = None;

        while let Some(msg) = stream.message().await? {
            match msg.payload {
                Some(SealPayload::Metadata(meta)) => {
                    evidence_id = meta.evidence_id;
                    complaint_ref = meta.complaint_or_helpform_ref;
                    mime_type = meta.mime_type;
                    declared_size = meta.declared_byte_size;
                    let hint = usize::try_from(declared_size.max(0)).unwrap_or(0);
                    if hint > MAX_STREAM_BYTES {
                        return Err(Status::invalid_argument("ERR_PAYLOAD_TOO_LARGE: exceeds 64 MiB limit"));
                    }
                    payload = Some(Vec::with_capacity(hint));
                }
                Some(SealPayload::Chunk(bytes)) => {
                    let buf = payload.get_or_insert_with(Vec::new);
                    if buf.len().saturating_add(bytes.len()) > MAX_STREAM_BYTES {
                        return Err(Status::invalid_argument("ERR_PAYLOAD_TOO_LARGE: exceeds 64 MiB limit"));
                    }
                    buf.extend_from_slice(&bytes);
                }
                None => {}
            }
        }

        let raw = payload.unwrap_or_default();
        if declared_size > 0 && i64::try_from(raw.len()).unwrap_or(-1) != declared_size {
            return Err(Status::invalid_argument("ERR_DECLARED_SIZE_MISMATCH"));
        }

        let sealed = sec106b_sealer::seal_and_persist_evidence(
            &self.s3,
            &self.bucket,
            &self.keyring,
            &evidence_id,
            &complaint_ref,
            &mime_type,
            raw,
        )
        .await
        .map_err(|e| Status::invalid_argument(e.to_string()))?;

        Ok(Response::new(SealEvidenceResponse {
            seaweed_worm_key: sealed.seaweed_worm_key,
            sha256_digest: sealed.sha256_digest,
            rfc3161_timestamp_token: sealed.rfc3161_timestamp_token,
            pqc_mldsa_signature: sealed.pqc_mldsa_signature,
            s106b_certificate_worm_key: sealed.s106b_certificate_worm_key,
            sanitized_byte_size: sealed.sanitized_byte_size,
            sealed_at_utc: sealed.sealed_at_utc,
        }))
    }

    async fn verify_evidence_integrity(
        &self,
        request: Request<VerifyEvidenceIntegrityRequest>,
    ) -> Result<Response<VerifyEvidenceIntegrityResponse>, Status> {
        let req = request.into_inner();
        let bytes = s3_worm::get_worm_object(&self.s3, &self.bucket, &req.seaweed_worm_key)
            .await
            .map_err(Status::not_found)?;
        let digest_bytes = Sha256::digest(&bytes);
        let actual = hex::encode(digest_bytes);
        if actual != req.expected_sha256_digest {
            return Ok(Response::new(VerifyEvidenceIntegrityResponse {
                is_valid: false,
                actual_sha256_digest: actual,
                failure_reason: "ERR_EVIDENCE_DIGEST_MISMATCH".to_string(),
            }));
        }
        if !req.pqc_mldsa_signature.is_empty()
            && !self.keyring.verify_pq_detached(&digest_bytes, &req.pqc_mldsa_signature)
        {
            return Ok(Response::new(VerifyEvidenceIntegrityResponse {
                is_valid: false,
                actual_sha256_digest: actual,
                failure_reason: "ERR_EVIDENCE_PQC_SIGNATURE_INVALID".to_string(),
            }));
        }
        Ok(Response::new(VerifyEvidenceIntegrityResponse {
            is_valid: true,
            actual_sha256_digest: actual,
            failure_reason: String::new(),
        }))
    }

    async fn sign_co_gs_certificate(
        &self,
        request: Request<SignCoGsCertificateRequest>,
    ) -> Result<Response<SignCoGsCertificateResponse>, Status> {
        let req = request.into_inner();
        let signed = cogs_signer::sign_cogs_with_keyring(
            &self.keyring,
            &req.cogs_id,
            &req.certificate_serial,
            &req.p105_roll_number,
            &req.advocate_full_name,
            "ACTIVE",
            &req.issued_at_utc,
            &req.expires_at_utc,
        )
        .map_err(Status::internal)?;

        Ok(Response::new(SignCoGsCertificateResponse {
            signed_pdf_worm_key: signed.signed_pdf_worm_key,
            pdf_sha256_digest: signed.pdf_sha256_digest,
            qr_cbor_base45_token: signed.qr_cbor_base45_payload,
            qr_cbor_signature_hex: signed.pqc_mldsa_signature_hex,
        }))
    }

    async fn verify_co_gsqr_token(
        &self,
        request: Request<VerifyCoGsqrTokenRequest>,
    ) -> Result<Response<VerifyCoGsqrTokenResponse>, Status> {
        let req = request.into_inner();
        match cogs_signer::verify_cogs_qr_token(&self.keyring, &req.qr_cbor_base45_token) {
            Ok(claim) => {
                let canonical = format!(
                    "{}|{}|{}|{}|{}|{}",
                    claim.serial, claim.p105, claim.name, claim.status, claim.issued, claim.expires
                );
                Ok(Response::new(VerifyCoGsqrTokenResponse {
                    cryptographic_signature_valid: true,
                    certificate_serial: claim.serial,
                    p105_roll_number: claim.p105,
                    issued_at_utc: claim.issued,
                    expires_at_utc: claim.expires,
                    pdf_sha256_digest: hex::encode(Sha256::digest(canonical.as_bytes())),
                }))
            }
            Err(_) => Ok(Response::new(VerifyCoGsqrTokenResponse {
                cryptographic_signature_valid: false,
                ..Default::default()
            })),
        }
    }

    async fn scrub_aggregate_metrics(
        &self,
        request: Request<ScrubAggregateMetricsRequest>,
    ) -> Result<Response<ScrubAggregateMetricsResponse>, Status> {
        let req = request.into_inner();
        let raw_buckets: Vec<privacy_scrubber::CountyMetricBucket> = req
            .county_cells
            .into_iter()
            .map(|b| privacy_scrubber::CountyMetricBucket {
                county_code: b.county_code,
                county_name: b.county_name,
                office_region_id: b.office_region_id,
                raw_complaint_count: b.complaint_count,
                raw_recovered_kes: b.total_recovered_kes,
            })
            .collect();

        let (scrubbed, suppressed_count) =
            privacy_scrubber::scrub_county_k_anonymity(&raw_buckets, req.k_anonymity_threshold);

        let mut pii_redactions = 0i32;
        let scrubbed_scalar: std::collections::BTreeMap<String, String> = req
            .scalar_kpis
            .into_iter()
            .map(|(k, v)| {
                let (clean, c) = privacy_scrubber::redact_kenyan_pii(&v);
                pii_redactions += c;
                (k, clean)
            })
            .collect();

        let county_json: Vec<serde_json::Value> = scrubbed
            .into_iter()
            .map(|s| {
                serde_json::json!({
                    "county_code": s.county_code,
                    "county_name": s.county_name,
                    "office_region_id": s.office_region_id,
                    "complaint_count": s.complaint_count,
                    "total_recovered_kes": s.total_recovered_kes,
                    "suppressed": s.suppressed,
                })
            })
            .collect();

        let payload = serde_json::to_vec(&serde_json::json!({
            "snapshot_timestamp_utc": req.snapshot_timestamp_utc,
            "scalar_kpis": scrubbed_scalar,
            "county_cells": county_json,
        }))
        .map_err(|e| Status::internal(e.to_string()))?;

        let payload_sha256 = hex::encode(Sha256::digest(&payload));
        Ok(Response::new(ScrubAggregateMetricsResponse {
            scrubbed_json_payload: payload,
            suppressed_cells_count: suppressed_count,
            pii_redactions_applied: pii_redactions,
            payload_sha256,
        }))
    }

    async fn redact_whistleblower(
        &self,
        request: Request<RedactWhistleblowerRequest>,
    ) -> Result<Response<RedactWhistleblowerResponse>, Status> {
        let req = request.into_inner();
        let (redacted_text, replacement_count) = privacy_scrubber::redact_whistleblower_terms(
            &req.whistleblower_token,
            &req.raw_text,
            &req.sensitive_terms,
        );
        Ok(Response::new(RedactWhistleblowerResponse {
            redacted_text,
            replacement_count,
        }))
    }

    async fn render_watermarked_tile(
        &self,
        request: Request<RenderWatermarkedTileRequest>,
    ) -> Result<Response<RenderWatermarkedTileResponse>, Status> {
        let req = request.into_inner();
        let size = u32::try_from(req.tile_size_px.max(256)).unwrap_or(512);
        let cached_frame = self
            .doc_cache
            .get_or_fetch(&self.s3, &self.bucket, &req.seaweed_worm_key)
            .await;

        let (png_bytes, cols, rows) = tokio::task::spawn_blocking(move || {
            dlp_watermark::render_watermarked_png_tile(
                cached_frame.as_deref(),
                size,
                req.page_number,
                req.tile_x,
                req.tile_y,
                &req.viewer_staff_id,
                &req.viewer_ip_addr,
                &req.rendered_at_eat,
            )
        })
        .await
        .map_err(|e| Status::internal(e.to_string()))?
        .map_err(Status::internal)?;

        Ok(Response::new(RenderWatermarkedTileResponse {
            watermarked_png_bytes: png_bytes,
            total_pages: 1,
            grid_cols: cols,
            grid_rows: rows,
        }))
    }

    async fn compute_audit_merkle_hash(
        &self,
        request: Request<ComputeAuditMerkleHashRequest>,
    ) -> Result<Response<ComputeAuditMerkleHashResponse>, Status> {
        let r = request.into_inner();
        let mut hasher = Sha256::new();
        hasher.update(r.seq_id.to_string().as_bytes());
        hasher.update(b"|");
        hasher.update(r.prev_entry_hash.as_bytes());
        hasher.update(b"|");
        hasher.update(r.actor_sub.as_bytes());
        hasher.update(b"|");
        hasher.update(r.action_type.as_bytes());
        hasher.update(b"|");
        hasher.update(r.resource_table.as_bytes());
        hasher.update(b"|");
        hasher.update(r.resource_id.as_bytes());
        hasher.update(b"|");
        hasher.update(r.diff_json.as_bytes());
        hasher.update(b"|");
        hasher.update(r.occurred_at_utc.as_bytes());
        Ok(Response::new(ComputeAuditMerkleHashResponse {
            entry_hash: hex::encode(hasher.finalize()),
        }))
    }

    async fn export_subpoena_bundle(
        &self,
        request: Request<ExportSubpoenaBundleRequest>,
    ) -> Result<Response<ExportSubpoenaBundleResponse>, Status> {
        let req = request.into_inner();
        if req.requester_sub.is_empty()
            || req.break_glass_approver_sub.is_empty()
            || req.requester_sub == req.break_glass_approver_sub
        {
            return Err(Status::permission_denied(
                "DUAL_CUSTODY_REQUIRED: independent 2nd approver required",
            ));
        }

        let bundle = oais_packager::build_and_persist_subpoena_bundle(
            &self.s3,
            &self.bucket,
            &self.keyring,
            &req.subpoena_reference,
            &req.requesting_authority,
            &req.requester_sub,
            &req.break_glass_approver_sub,
            &req.bates_prefix,
            &req.complaint_refs,
        )
        .await
        .map_err(Status::internal)?;

        Ok(Response::new(ExportSubpoenaBundleResponse {
            bundle_worm_key: bundle.bundle_worm_key,
            bundle_sha256_digest: bundle.bundle_sha256_digest,
            bundle_pqc_mldsa_signature: bundle.bundle_pqc_mldsa_signature,
            total_bates_pages: bundle.total_bates_pages,
            first_bates_stamp: bundle.first_bates_stamp,
            last_bates_stamp: bundle.last_bates_stamp,
        }))
    }

    async fn package_oais_archive(
        &self,
        request: Request<PackageOaisArchiveRequest>,
    ) -> Result<Response<PackageOaisArchiveResponse>, Status> {
        let req = request.into_inner();
        let (sip_key, sha256_hex, size) = oais_packager::build_and_persist_oais_sip(
            &self.s3,
            &self.bucket,
            &req.complaint_id,
            &req.acc_ref_number,
            req.jsonld_preservation_manifest,
            req.ledger_csv_utf8,
            req.audit_csv_utf8,
        )
        .await
        .map_err(Status::internal)?;

        let (_, pq_sig_hex) = self.keyring.sign_canonical(&format!("{sip_key}|{sha256_hex}"));
        Ok(Response::new(PackageOaisArchiveResponse {
            sip_archive_worm_key: sip_key,
            sip_sha256_digest: sha256_hex,
            sip_pqc_mldsa_signature: hex::decode(&pq_sig_hex).unwrap_or_default(),
            archive_byte_size: i64::try_from(size).unwrap_or(i64::MAX),
        }))
    }
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    tracing_subscriber::fmt()
        .with_max_level(Level::INFO)
        .json()
        .init();

    let s3_endpoint = std::env::var("SEAWEED_S3_ENDPOINT")
        .or_else(|_| std::env::var("SEAWEEDFS_S3_ENDPOINT"))
        .unwrap_or_else(|_| "http://seaweedfs:8333".to_string());
    let bucket = std::env::var("SEAWEED_WORM_BUCKET")
        .or_else(|_| std::env::var("SEAWEEDFS_WORM_BUCKET"))
        .unwrap_or_else(|_| "accmis-sec106b-worm".to_string());

    let shared_cfg = aws_config::defaults(BehaviorVersion::latest())
        .region(Region::new("af-east-1"))
        .endpoint_url(&s3_endpoint)
        .load()
        .await;
    let s3_cfg = aws_sdk_s3::config::Builder::from(&shared_cfg)
        .force_path_style(true)
        .build();
    let s3 = S3Client::from_conf(s3_cfg);
    s3_worm::ensure_worm_bucket(&s3, &bucket).await;

    let port: u16 = std::env::var("VAULT_GRPC_PORT")
        .ok()
        .and_then(|p| p.parse().ok())
        .unwrap_or(50051);
    let addr = SocketAddr::from(([0, 0, 0, 0], port));

    let svc = VaultServiceImpl {
        s3,
        bucket,
        keyring: Arc::new(VaultKeyring::from_env()),
        doc_cache: Arc::new(DecodedDocCache::new()),
    };

    info!(%addr, %s3_endpoint, "Starting ACCMIS Sovereign Rust 1.100 Vault gRPC server");
    Server::builder()
        .http2_keepalive_interval(Some(Duration::from_secs(30)))
        .http2_keepalive_timeout(Some(Duration::from_secs(10)))
        .concurrency_limit_per_connection(64)
        .add_service(
            SovereignVaultServiceServer::new(svc)
                .max_decoding_message_size(16 * 1024 * 1024)
                .max_encoding_message_size(16 * 1024 * 1024),
        )
        .serve_with_shutdown(addr, async {
            let _ = tokio::signal::ctrl_c().await;
            info!("Shutting down ACCMIS Sovereign Vault gracefully");
        })
        .await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_k_anonymity_complementary_suppression() {
        let input = vec![
            privacy_scrubber::CountyMetricBucket {
                county_code: 5,
                county_name: "Lamu".into(),
                office_region_id: "MOMBASA_REG".into(),
                raw_complaint_count: 2,
                raw_recovered_kes: "120000.00".into(),
            },
            privacy_scrubber::CountyMetricBucket {
                county_code: 4,
                county_name: "Tana River".into(),
                office_region_id: "MOMBASA_REG".into(),
                raw_complaint_count: 6,
                raw_recovered_kes: "450000.00".into(),
            },
            privacy_scrubber::CountyMetricBucket {
                county_code: 47,
                county_name: "Nairobi".into(),
                office_region_id: "NAIROBI_HQ".into(),
                raw_complaint_count: 142,
                raw_recovered_kes: "11250000.00".into(),
            },
        ];
        let (scrubbed, suppressed_count) = privacy_scrubber::scrub_county_k_anonymity(&input, 5);
        assert_eq!(suppressed_count, 2);
        assert!(scrubbed[0].suppressed, "Lamu (<5) must be suppressed");
        assert!(
            scrubbed[1].suppressed,
            "Smallest positive neighbor must be complementarily suppressed"
        );
        assert!(!scrubbed[2].suppressed, "Nairobi (142) must remain visible");
    }

    #[test]
    fn test_kenyan_pii_redaction() {
        let raw = "Complainant 0712345678 ID 29845120 KRA A001234567Z paid advocate.";
        let (clean, count) = privacy_scrubber::redact_kenyan_pii(raw);
        assert_eq!(count, 3);
        assert!(!clean.contains("0712345678"));
        assert!(!clean.contains("29845120"));
        assert!(!clean.contains("A001234567Z"));
    }

    #[test]
    fn test_hybrid_pqc_cogs_roundtrip() {
        let kr = VaultKeyring::from_env();
        let canonical = "COGS-2026-00097|P.105/12345/20|Jane Wanjiku|ACTIVE|2026-12-03|2027-03-03";
        let (ed_sig, pq_sig) = kr.sign_canonical(canonical);
        assert!(cogs_signer::verify_cogs_signatures(
            canonical,
            &ed_sig,
            &kr.ed_pk_hex,
            &pq_sig,
            &kr.pq_pk_hex
        ));
    }

    #[test]
    fn test_fast_dlp_tile_png_output() {
        let (png, cols, rows) = dlp_watermark::render_watermarked_png_tile(
            None,
            512,
            1,
            0,
            0,
            "SC-OAG-042",
            "10.24.8.19",
            "2026-12-03T02:00:00+03:00",
        )
        .expect("png render");
        assert_eq!((cols, rows), (1, 1));
        assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
    }
}
