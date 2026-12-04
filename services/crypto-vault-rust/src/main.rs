#![forbid(unsafe_code)]
// tonic RPC handlers must return `tonic::Status` (176 B); every fallible helper on the request path
// returns it directly so `?` composes without conversions. Boxing would add a heap allocation per
// error for no benefit, so the size lint is intentionally relaxed crate-wide.
#![allow(clippy::result_large_err)]

mod canonical;
mod cdr_sanitizer;
mod cogs_signer;
mod config;
mod dlp_watermark;
mod dual_custody;
mod health;
mod ids;
mod keyring;
mod oais_packager;
mod pdf_render;
mod privacy_scrubber;
mod rfc3161;
mod s3_worm;
mod sec106b_sealer;
mod tile_cache;

#[allow(clippy::doc_lazy_continuation)]
pub mod vaultpb {
    tonic::include_proto!("accmis.vault.v1");
}

use aws_config::BehaviorVersion;
use aws_sdk_s3::{config::Region, Client as S3Client};
use config::{VaultConfig, VaultMode};
use keyring::VaultKeyring;
use sec106b_sealer::{EvidenceBuffer, SealDeps, SealInput, MAX_EVIDENCE_BYTES};
use sha2::{Digest, Sha256};
use std::sync::{atomic::Ordering, Arc};
use std::time::Duration;
use tile_cache::DecodedDocCache;
use tonic::transport::{Certificate, Identity, Server, ServerTlsConfig};
use tonic::{Request, Response, Status, Streaming};
use tracing::{info, warn, Level};
use vaultpb::{
    seal_evidence_request::Payload as SealPayload,
    sovereign_vault_service_server::{SovereignVaultService, SovereignVaultServiceServer},
    ComputeAuditMerkleHashRequest, ComputeAuditMerkleHashResponse, ExportSubpoenaBundleRequest,
    ExportSubpoenaBundleResponse, ExportTargetSystem, PackageOaisArchiveRequest, PackageOaisArchiveResponse,
    RedactWhistleblowerRequest, RedactWhistleblowerResponse, RenderWatermarkedTileRequest,
    RenderWatermarkedTileResponse, ScrubAggregateMetricsRequest, ScrubAggregateMetricsResponse,
    SealEvidenceRequest, SealEvidenceResponse, SignCoGsCertificateRequest, SignCoGsCertificateResponse,
    SubpoenaEvidenceItem, VerifyCoGsqrTokenRequest, VerifyCoGsqrTokenResponse, VerifyEvidenceIntegrityRequest,
    VerifyEvidenceIntegrityResponse,
};
use zeroize::Zeroizing;

const MAX_GRPC_MESSAGE_BYTES: usize = 16 * 1024 * 1024;

struct VaultServiceImpl {
    s3: S3Client,
    bucket: String,
    keyring: Arc<VaultKeyring>,
    doc_cache: Arc<DecodedDocCache>,
    http: reqwest::Client,
    tsa_url: Option<String>,
    k_floor: i64,
    oidc: Option<Arc<dual_custody::OidcVerifier>>,
}

impl VaultServiceImpl {
    fn deps(&self) -> SealDeps<'_> {
        SealDeps {
            s3: &self.s3,
            bucket: &self.bucket,
            keyring: &self.keyring,
            http: &self.http,
            tsa_url: self.tsa_url.as_deref(),
        }
    }
}

fn evidence_refs(items: Vec<SubpoenaEvidenceItem>) -> Vec<oais_packager::EvidenceRef> {
    items
        .into_iter()
        .map(|i| oais_packager::EvidenceRef {
            evidence_id: i.evidence_id,
            exhibit_label: i.exhibit_label,
            worm_key: i.seaweed_worm_key,
            sha256: i.sha256_digest.to_ascii_lowercase(),
            certificate_worm_key: i.s106b_certificate_worm_key,
        })
        .collect()
}

/// Reads the client stream under the vault.proto contract: metadata first and only first,
/// then chunks totalling exactly `declared_byte_size` (M-01, M-03). The buffer is allocated
/// once at the declared size (no reallocation copies left behind) and is zeroed on every
/// exit path, including cancellation (M-13).
async fn read_seal_stream(
    stream: &mut Streaming<SealEvidenceRequest>,
) -> Result<(vaultpb::SealEvidenceMetadata, EvidenceBuffer), Status> {
    let first = stream
        .message()
        .await?
        .ok_or_else(|| Status::invalid_argument("ERR_EMPTY_STREAM: metadata message required"))?;
    let meta = match first.payload {
        Some(SealPayload::Metadata(m)) => m,
        Some(SealPayload::Chunk(_)) => return Err(Status::invalid_argument("ERR_CHUNK_BEFORE_METADATA")),
        None => return Err(Status::invalid_argument("ERR_MISSING_PAYLOAD")),
    };
    let declared = usize::try_from(meta.declared_byte_size)
        .map_err(|_| Status::invalid_argument("ERR_DECLARED_SIZE_MISMATCH: negative declared_byte_size"))?;
    if declared > MAX_EVIDENCE_BYTES {
        return Err(Status::resource_exhausted("ERR_PAYLOAD_TOO_LARGE: exceeds 64 MiB limit"));
    }
    ids::opaque_id(&meta.evidence_id, "evidence_id")?;
    ids::case_ref(&meta.complaint_or_helpform_ref, "complaint_or_helpform_ref")?;

    let mut buf: EvidenceBuffer = Zeroizing::new(Vec::with_capacity(declared));
    while let Some(msg) = stream.message().await? {
        match msg.payload {
            Some(SealPayload::Chunk(chunk)) => {
                let chunk = Zeroizing::new(chunk);
                if buf.len().saturating_add(chunk.len()) > declared {
                    return Err(Status::invalid_argument("ERR_DECLARED_SIZE_MISMATCH: more bytes than declared"));
                }
                buf.extend_from_slice(&chunk);
            }
            Some(SealPayload::Metadata(_)) => {
                return Err(Status::invalid_argument("ERR_METADATA_AFTER_FIRST_MESSAGE"));
            }
            None => return Err(Status::invalid_argument("ERR_MISSING_PAYLOAD")),
        }
    }
    if buf.len() != declared {
        return Err(Status::invalid_argument("ERR_DECLARED_SIZE_MISMATCH: fewer bytes than declared"));
    }
    Ok((meta, buf))
}

#[tonic::async_trait]
impl SovereignVaultService for VaultServiceImpl {
    async fn seal_evidence(
        &self,
        request: Request<Streaming<SealEvidenceRequest>>,
    ) -> Result<Response<SealEvidenceResponse>, Status> {
        let mut stream = request.into_inner();
        let (meta, raw) = read_seal_stream(&mut stream).await?;
        let input = SealInput {
            evidence_id: meta.evidence_id,
            complaint_ref: meta.complaint_or_helpform_ref,
            declared_mime_type: meta.mime_type,
            original_filename: meta.original_filename,
            uploader_sub: meta.uploader_sub,
            intake_channel: meta.intake_channel,
            is_physical_original_returned: meta.is_physical_original_returned,
            physical_exhibit_bag_barcode: meta.physical_exhibit_bag_barcode,
        };
        let record = sec106b_sealer::seal_and_persist_evidence(&self.deps(), input, raw).await?;
        Ok(Response::new(SealEvidenceResponse {
            rfc3161_timestamp_token: record.rfc3161_token(),
            pqc_mldsa_signature: record.mldsa65_sig(),
            seaweed_worm_key: record.evidence_worm_key,
            sha256_digest: record.sha256_digest,
            s106b_certificate_worm_key: record.certificate_worm_key,
            sanitized_byte_size: record.sanitized_byte_size,
            sealed_at_utc: record.sealed_at_utc,
        }))
    }

    async fn verify_evidence_integrity(
        &self,
        request: Request<VerifyEvidenceIntegrityRequest>,
    ) -> Result<Response<VerifyEvidenceIntegrityResponse>, Status> {
        let req = request.into_inner();
        if !sec106b_sealer::is_evidence_key(&req.seaweed_worm_key) {
            return Err(Status::invalid_argument("ERR_INVALID_IDENTIFIER: seaweed_worm_key"));
        }
        let outcome = sec106b_sealer::verify_sealed_evidence(
            &self.deps(),
            &req.seaweed_worm_key,
            &req.expected_sha256_digest,
            &req.pqc_mldsa_signature,
        )
        .await?;
        Ok(Response::new(VerifyEvidenceIntegrityResponse {
            is_valid: outcome.failure.is_none(),
            actual_sha256_digest: outcome.actual_sha256,
            failure_reason: outcome.failure.unwrap_or_default().to_string(),
        }))
    }

    async fn sign_co_gs_certificate(
        &self,
        request: Request<SignCoGsCertificateRequest>,
    ) -> Result<Response<SignCoGsCertificateResponse>, Status> {
        let req = request.into_inner();
        let signed = cogs_signer::sign_and_persist(
            &self.s3,
            &self.bucket,
            &self.keyring,
            cogs_signer::CoGSRequest {
                cogs_id: &req.cogs_id,
                serial: &req.certificate_serial,
                p105: &req.p105_roll_number,
                full_name: &req.advocate_full_name,
                law_firm_name: &req.law_firm_name,
                approved_by_counsel_name: &req.approved_by_counsel_name,
                issued_at_utc: &req.issued_at_utc,
                expires_at_utc: &req.expires_at_utc,
            },
        )
        .await?;
        Ok(Response::new(SignCoGsCertificateResponse {
            signed_pdf_worm_key: signed.pdf_worm_key,
            pdf_sha256_digest: signed.pdf_sha256,
            qr_cbor_base45_token: signed.qr_token,
            qr_cbor_signature_hex: signed.mldsa65_sig_hex,
        }))
    }

    async fn verify_co_gsqr_token(
        &self,
        request: Request<VerifyCoGsqrTokenRequest>,
    ) -> Result<Response<VerifyCoGsqrTokenResponse>, Status> {
        let req = request.into_inner();
        match cogs_signer::verify_token(&self.s3, &self.bucket, &self.keyring, &req.qr_cbor_base45_token).await {
            Ok(record) => Ok(Response::new(VerifyCoGsqrTokenResponse {
                cryptographic_signature_valid: true,
                certificate_serial: record.claim.serial,
                p105_roll_number: record.claim.p105,
                issued_at_utc: record.claim.issued,
                expires_at_utc: record.claim.expires,
                pdf_sha256_digest: record.pdf_sha256,
            })),
            Err(code) => {
                info!(code, "CoGS QR token failed hybrid verification");
                Ok(Response::new(VerifyCoGsqrTokenResponse {
                    cryptographic_signature_valid: false,
                    ..Default::default()
                }))
            }
        }
    }

    async fn scrub_aggregate_metrics(
        &self,
        request: Request<ScrubAggregateMetricsRequest>,
    ) -> Result<Response<ScrubAggregateMetricsResponse>, Status> {
        let req = request.into_inner();
        let target = match ExportTargetSystem::try_from(req.target_system) {
            Ok(ExportTargetSystem::OagLcms) => privacy_scrubber::Target::Lcms,
            Ok(ExportTargetSystem::OagDashboard) => privacy_scrubber::Target::Dashboard,
            _ => return Err(Status::invalid_argument("ERR_EXPORT_TARGET_REQUIRED: LCMS or DASHBOARD")),
        };
        ids::utc_timestamp(&req.snapshot_timestamp_utc, "snapshot_timestamp_utc")?;

        // Caller-supplied labels are discarded; count those that differed from reference data.
        let discarded_labels = req
            .county_cells
            .iter()
            .filter(|c| {
                let authoritative = privacy_scrubber::KENYA_COUNTIES.iter().find(|(code, _, _)| *code == c.county_code);
                match authoritative {
                    Some((_, name, region)) => {
                        (!c.county_name.is_empty() && c.county_name != *name)
                            || (!c.office_region_id.is_empty() && c.office_region_id != *region)
                    }
                    None => true,
                }
            })
            .count();

        let out = privacy_scrubber::scrub(privacy_scrubber::ScrubInput {
            target,
            k: i64::from(req.k_anonymity_threshold).max(self.k_floor),
            snapshot_timestamp_utc: req.snapshot_timestamp_utc,
            scalar_kpis: req.scalar_kpis.into_iter().collect(),
            county_cells: req
                .county_cells
                .into_iter()
                .map(|c| privacy_scrubber::CountyCellIn {
                    county_code: c.county_code,
                    complaint_count: c.complaint_count,
                    total_recovered_kes: c.total_recovered_kes,
                })
                .collect(),
            soppec_cells: req
                .soppec_cells
                .into_iter()
                .map(|s| privacy_scrubber::SoppecCellIn {
                    soppec_code: s.soppec_code,
                    allegation_count: s.allegation_count,
                    total_claimed_kes: s.total_claimed_kes,
                })
                .collect(),
            discarded_labels: i32::try_from(discarded_labels).unwrap_or(i32::MAX),
        })
        .map_err(|e| match e {
            privacy_scrubber::ScrubError::Schema(_) => Status::internal(e.to_string()),
            other => Status::invalid_argument(other.to_string()),
        })?;

        let payload = serde_json::to_vec(&out.payload).map_err(|e| Status::internal(e.to_string()))?;
        let payload_sha256 = hex::encode(Sha256::digest(&payload));
        Ok(Response::new(ScrubAggregateMetricsResponse {
            scrubbed_json_payload: payload,
            suppressed_cells_count: out.suppressed_cells,
            pii_redactions_applied: out.withheld_fields,
            payload_sha256,
        }))
    }

    async fn redact_whistleblower(
        &self,
        request: Request<RedactWhistleblowerRequest>,
    ) -> Result<Response<RedactWhistleblowerResponse>, Status> {
        let req = request.into_inner();
        ids::inf_token(&req.whistleblower_token)?;
        let (redacted_text, replacement_count) = tokio::task::spawn_blocking(move || {
            privacy_scrubber::redact_whistleblower_terms(&req.whistleblower_token, &req.raw_text, &req.sensitive_terms)
        })
        .await
        .map_err(|e| Status::internal(e.to_string()))?
        .map_err(|e| Status::invalid_argument(e.to_string()))?;
        Ok(Response::new(RedactWhistleblowerResponse { redacted_text, replacement_count }))
    }

    async fn render_watermarked_tile(
        &self,
        request: Request<RenderWatermarkedTileRequest>,
    ) -> Result<Response<RenderWatermarkedTileResponse>, Status> {
        let req = request.into_inner();
        if req.page_number < 1 {
            return Err(Status::invalid_argument("ERR_INVALID_PAGE_NUMBER: pages are 1-indexed"));
        }
        if req.viewer_staff_id.trim().is_empty() || req.viewer_ip_addr.trim().is_empty() {
            return Err(Status::invalid_argument("ERR_CANARY_IDENTITY_REQUIRED: staff id and IP are mandatory"));
        }
        let size = u32::try_from(if req.tile_size_px <= 0 { 512 } else { req.tile_size_px }).unwrap_or(512);
        let page = self
            .doc_cache
            .get_or_render(&self.s3, &self.bucket, &req.seaweed_worm_key, req.page_number)
            .await?;
        let total_pages = i32::try_from(page.total_pages).unwrap_or(i32::MAX);
        let (png, cols, rows) = tokio::task::spawn_blocking(move || {
            dlp_watermark::render_watermarked_png_tile(
                &page.image,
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
        .map_err(Status::out_of_range)?;
        Ok(Response::new(RenderWatermarkedTileResponse {
            watermarked_png_bytes: png,
            total_pages,
            grid_cols: cols,
            grid_rows: rows,
        }))
    }

    async fn compute_audit_merkle_hash(
        &self,
        request: Request<ComputeAuditMerkleHashRequest>,
    ) -> Result<Response<ComputeAuditMerkleHashResponse>, Status> {
        // NOTE: the '|'-joined encoding is kept bit-for-bit for compatibility with the existing
        // audit_merkle_log chain (seeded hashes). See review notes: a length-prefixed v2 encoding
        // should be introduced with a chain-version column rather than changed in place.
        let r = request.into_inner();
        let mut hasher = Sha256::new();
        for (i, part) in [
            r.seq_id.to_string().as_bytes(),
            r.prev_entry_hash.as_bytes(),
            r.actor_sub.as_bytes(),
            r.action_type.as_bytes(),
            r.resource_table.as_bytes(),
            r.resource_id.as_bytes(),
            r.diff_json.as_bytes(),
            r.occurred_at_utc.as_bytes(),
        ]
        .iter()
        .enumerate()
        {
            if i > 0 {
                hasher.update(b"|");
            }
            hasher.update(part);
        }
        Ok(Response::new(ComputeAuditMerkleHashResponse { entry_hash: hex::encode(hasher.finalize()) }))
    }

    async fn export_subpoena_bundle(
        &self,
        request: Request<ExportSubpoenaBundleRequest>,
    ) -> Result<Response<ExportSubpoenaBundleResponse>, Status> {
        let req = request.into_inner();
        let oidc = self
            .oidc
            .as_ref()
            .ok_or_else(|| Status::failed_precondition("ERR_DUAL_CUSTODY_REQUIRED: identity provider not configured"))?;
        let now = chrono::Utc::now().timestamp();
        let requester = oidc.verify(&req.requester_access_token, now).await?;
        let approval = oidc.verify(&req.dual_custody_approval_token, now).await?;
        let verified = dual_custody::check_scope(
            &requester,
            &approval,
            &dual_custody::SubpoenaScope {
                subpoena_reference: &req.subpoena_reference,
                requester_sub: &req.requester_sub,
                approver_sub: &req.break_glass_approver_sub,
                complaint_refs: &req.complaint_refs,
            },
            oidc.required_acr(),
        )?;

        // Burn the approval (single use across all replicas) before producing anything.
        let marker_key = format!("worm/ediscovery/approvals/{}.json", hex::encode(Sha256::digest(verified.jti.as_bytes())));
        let marker = serde_json::to_vec(&serde_json::json!({
            "jti_sha256": hex::encode(Sha256::digest(verified.jti.as_bytes())),
            "subpoena_reference": req.subpoena_reference,
            "requester_sub": req.requester_sub,
            "approver_sub": verified.approver_sub,
            "used_at_utc": chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Secs, true),
        }))
        .map_err(|e| Status::internal(e.to_string()))?;
        let marker_digest = hex::encode(Sha256::digest(&marker));
        if !s3_worm::put_worm_object_if_absent(&self.s3, &self.bucket, &marker_key, marker, "application/json", &marker_digest, "Kenya-EDiscovery-DualCustody-Approval")
            .await?
        {
            return Err(Status::permission_denied("ERR_DUAL_CUSTODY_REQUIRED: approval already used"));
        }

        let bundle = oais_packager::build_and_persist_subpoena_bundle(
            &self.deps(),
            oais_packager::SubpoenaRequest {
                subpoena_reference: &req.subpoena_reference,
                requesting_authority: &req.requesting_authority,
                requester_sub: &req.requester_sub,
                approver_sub: &verified.approver_sub,
                approval_jti: &verified.jti,
                bates_prefix: &req.bates_prefix,
                complaint_refs: &req.complaint_refs,
                approved_evidence_ids: verified.approved_evidence_ids.as_ref(),
                evidence: evidence_refs(req.evidence_items),
                ledger_appendix_json: &req.ledger_appendix_json,
                audit_trail_appendix_json: &req.audit_trail_appendix_json,
            },
        )
        .await?;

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
        let sip = oais_packager::build_and_persist_oais_sip(
            &self.deps(),
            &self.keyring,
            oais_packager::SipRequest {
                complaint_id: &req.complaint_id,
                acc_ref_number: &req.acc_ref_number,
                preservation_jsonld: req.jsonld_preservation_manifest,
                ledger_csv: req.ledger_csv_utf8,
                audit_csv: req.audit_csv_utf8,
                evidence: evidence_refs(req.evidence_items),
            },
        )
        .await?;
        Ok(Response::new(PackageOaisArchiveResponse {
            sip_archive_worm_key: sip.worm_key,
            sip_sha256_digest: sip.sha256,
            sip_pqc_mldsa_signature: sip.mldsa65_sig,
            archive_byte_size: i64::try_from(sip.size).unwrap_or(i64::MAX),
        }))
    }
}

async fn shutdown_signal() {
    #[cfg(unix)]
    {
        use tokio::signal::unix::{signal, SignalKind};
        match signal(SignalKind::terminate()) {
            Ok(mut term) => {
                tokio::select! {
                    _ = term.recv() => {},
                    _ = tokio::signal::ctrl_c() => {},
                }
            }
            Err(_) => {
                let _ = tokio::signal::ctrl_c().await;
            }
        }
    }
    #[cfg(not(unix))]
    {
        let _ = tokio::signal::ctrl_c().await;
    }
    info!("Shutting down ACCMIS Sovereign Vault gracefully");
}

async fn load_tls(paths: &config::TlsPaths) -> Result<ServerTlsConfig, Box<dyn std::error::Error>> {
    let read = |p: &std::path::Path| {
        let p = p.to_path_buf();
        async move { tokio::fs::read(&p).await.map_err(|e| format!("mTLS material {} unreadable: {e}", p.display())) }
    };
    let cert = read(&paths.cert).await?;
    let key = Zeroizing::new(read(&paths.key).await?);
    let ca = read(&paths.client_ca).await?;
    Ok(ServerTlsConfig::new()
        .identity(Identity::from_pem(cert, key.as_slice()))
        .client_ca_root(Certificate::from_pem(ca)))
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    if std::env::args().nth(1).as_deref() == Some("--healthcheck") {
        let addr = config::parse_listen_addr(
            "VAULT_HEALTH_LISTEN_ADDR",
            std::env::var("VAULT_HEALTH_LISTEN_ADDR").ok(),
            "0.0.0.0:8080",
        )?;
        std::process::exit(if health::probe(addr) { 0 } else { 1 });
    }

    tracing_subscriber::fmt().with_max_level(Level::INFO).json().init();
    let cfg = VaultConfig::from_env()?;
    if cfg.mode == VaultMode::Development {
        warn!("VAULT_MODE=development: development keys and missing TSA are tolerated; never use in production");
    }

    // aws-sdk links aws-lc-rs too; pin the process-wide rustls provider to ring (tonic tls-ring).
    rustls::crypto::ring::default_provider()
        .install_default()
        .map_err(|_| std::io::Error::other("rustls crypto provider already installed"))?;

    let shared_cfg = aws_config::defaults(BehaviorVersion::latest())
        .region(Region::new("af-east-1"))
        .endpoint_url(&cfg.s3_endpoint)
        .load()
        .await;
    let s3 = S3Client::from_conf(aws_sdk_s3::config::Builder::from(&shared_cfg).force_path_style(true).build());

    let keyring = Arc::new(VaultKeyring::load(cfg.mode).await?);

    let readiness = Arc::new(health::Readiness::default());
    readiness.keyring.store(true, Ordering::Release);
    readiness.tsa_required.store(cfg.mode == VaultMode::Production, Ordering::Release);
    readiness.tsa_configured.store(cfg.tsa_url.is_some(), Ordering::Release);
    tokio::spawn(health::storage_supervisor(s3.clone(), cfg.bucket.clone(), Arc::clone(&readiness)));
    let health_addr = cfg.health_addr;
    let health_state = Arc::clone(&readiness);
    tokio::spawn(async move {
        if let Err(e) = health::serve(health_addr, health_state).await {
            tracing::error!(error = %e, "health listener failed");
        }
    });

    let http = reqwest::Client::builder().timeout(Duration::from_secs(15)).build()?;
    let oidc = cfg
        .oidc
        .clone()
        .map(|o| Arc::new(dual_custody::OidcVerifier::new(o, http.clone())));
    if oidc.is_none() {
        warn!("KEYCLOAK_ISSUER_URL/KEYCLOAK_JWKS_URL unset: ExportSubpoenaBundle will refuse all requests");
    }

    let svc = VaultServiceImpl {
        s3,
        bucket: cfg.bucket.clone(),
        keyring,
        doc_cache: Arc::new(DecodedDocCache::new(cfg.tile_cache_bytes)),
        http,
        tsa_url: cfg.tsa_url.clone(),
        k_floor: cfg.k_anonymity_floor,
        oidc,
    };

    let mut builder = Server::builder()
        .http2_keepalive_interval(Some(Duration::from_secs(30)))
        .http2_keepalive_timeout(Some(Duration::from_secs(10)))
        .concurrency_limit_per_connection(64);
    match &cfg.tls {
        Some(paths) => builder = builder.tls_config(load_tls(paths).await?)?,
        None => warn!("VAULT_INSECURE_PLAINTEXT=1: gRPC served WITHOUT mTLS (development only)"),
    }

    info!(addr = %cfg.grpc_addr, s3_endpoint = %cfg.s3_endpoint, mtls = cfg.tls.is_some(), "Starting ACCMIS Sovereign Vault gRPC server");
    builder
        .add_service(
            SovereignVaultServiceServer::new(svc)
                .max_decoding_message_size(MAX_GRPC_MESSAGE_BYTES)
                .max_encoding_message_size(MAX_GRPC_MESSAGE_BYTES),
        )
        .serve_with_shutdown(cfg.grpc_addr, shutdown_signal())
        .await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn dlp_tile_embeds_canary_and_rejects_out_of_grid_tiles() {
        let frame = image::RgbaImage::from_pixel(600, 300, image::Rgba([255, 255, 255, 255]));
        let (png, cols, rows) = dlp_watermark::render_watermarked_png_tile(
            &frame, 512, 1, 1, 0, "SC-OAG-042", "10.24.8.19", "2026-12-03T02:00:00+03:00",
        )
        .expect("png render");
        assert_eq!((cols, rows), (2, 1));
        assert_eq!(&png[..8], b"\x89PNG\r\n\x1a\n");
        assert!(dlp_watermark::render_watermarked_png_tile(&frame, 512, 1, 2, 0, "s", "ip", "t").is_err());
    }
}
