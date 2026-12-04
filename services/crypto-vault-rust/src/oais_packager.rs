use crate::{cogs_signer::VaultKeyring, s3_worm::put_worm_object};
use aws_sdk_s3::Client as S3Client;
use chrono::Utc;
use lopdf::{
    content::{Content, Operation},
    dictionary, Document, Object, Stream,
};
use serde::Serialize;
use sha2::{Digest, Sha256};
use std::io::Cursor;
use tar::{Builder, Header};

#[derive(Serialize)]
struct OaisManifest {
    standard: &'static str,
    complaint_id: String,
    acc_ref_number: String,
    packaged_at_utc: String,
    artifact_count: usize,
}

pub struct SubpoenaBundleArtifact {
    pub bundle_worm_key: String,
    pub bundle_sha256_digest: String,
    pub bundle_pqc_mldsa_signature: Vec<u8>,
    pub total_bates_pages: i32,
    pub first_bates_stamp: String,
    pub last_bates_stamp: String,
}

#[allow(clippy::too_many_arguments)]
pub async fn build_and_persist_subpoena_bundle(
    s3: &S3Client,
    bucket: &str,
    keyring: &VaultKeyring,
    subpoena_ref: &str,
    requesting_authority: &str,
    requester_sub: &str,
    approver_sub: &str,
    bates_prefix: &str,
    complaint_refs: &[String],
) -> Result<SubpoenaBundleArtifact, String> {
    let prefix = if bates_prefix.trim().is_empty() { "ACC-SUB" } else { bates_prefix.trim() };
    let sub_ref = subpoena_ref.to_string();
    let auth = requesting_authority.to_string();
    let req_s = requester_sub.to_string();
    let app_s = approver_sub.to_string();
    let refs = complaint_refs.to_vec();
    let pfx = prefix.to_string();

    let (pdf_bytes, total_pages, first_stamp, last_stamp) = tokio::task::spawn_blocking(move || {
        let mut doc = Document::with_version("1.7");
        let pages_id = doc.new_object_id();
        let font_id = doc.add_object(dictionary! {
            "Type" => "Font",
            "Subtype" => "Type1",
            "BaseFont" => "Helvetica-Bold",
        });
        let resources_id = doc.add_object(dictionary! {
            "Font" => dictionary! { "F1" => font_id },
        });

        let entries = if refs.is_empty() { vec!["COVER-INDEX".to_string()] } else { refs };
        let mut page_ids = Vec::with_capacity(entries.len());

        for (idx, cref) in entries.iter().enumerate() {
            let bates_num = format!("{pfx}-{:04}", idx + 1);
            let content = Content {
                operations: vec![
                    Operation::new("BT", vec![]),
                    Operation::new("Tf", vec!["F1".into(), 12.into()]),
                    Operation::new("Td", vec![50.into(), 760.into()]),
                    Operation::new("Tj", vec![Object::string_literal(format!(
                        "OAG/ACC E-DISCOVERY SUBPOENA | REF: {sub_ref} | AUTH: {auth}"
                    ))]),
                    Operation::new("Td", vec![0.into(), (-24).into()]),
                    Operation::new("Tj", vec![Object::string_literal(format!(
                        "DOCKET: {cref} | DUAL-CUSTODY: {req_s} + {app_s}"
                    ))]),
                    Operation::new("Td", vec![340.into(), (-690).into()]),
                    Operation::new("Tj", vec![Object::string_literal(format!("BATES: {bates_num}"))]),
                    Operation::new("ET", vec![]),
                ],
            };
            let encoded = content.encode().map_err(|e| e.to_string())?;
            let content_id = doc.add_object(Stream::new(dictionary! {}, encoded));
            let page_id = doc.add_object(dictionary! {
                "Type" => "Page",
                "Parent" => pages_id,
                "MediaBox" => vec![0.into(), 0.into(), 595.into(), 842.into()],
                "Contents" => content_id,
                "Resources" => resources_id,
            });
            page_ids.push(page_id);
        }

        let count = i32::try_from(page_ids.len()).unwrap_or(1);
        doc.objects.insert(
            pages_id,
            Object::Dictionary(dictionary! {
                "Type" => "Pages",
                "Kids" => page_ids.into_iter().map(Object::Reference).collect::<Vec<_>>(),
                "Count" => count,
            }),
        );
        let catalog_id = doc.add_object(dictionary! {
            "Type" => "Catalog",
            "Pages" => pages_id,
        });
        doc.trailer.set("Root", catalog_id);

        let mut buf = Vec::with_capacity(16 * 1024);
        doc.save_to(&mut buf).map_err(|e| format!("ERR_BATES_PDF_SAVE: {e}"))?;
        Ok::<_, String>((buf, count, format!("{pfx}-0001"), format!("{pfx}-{count:04}")))
    })
    .await
    .map_err(|e| format!("ERR_TASK_JOIN: {e}"))??;

    let sha256_hex = hex::encode(Sha256::digest(&pdf_bytes));
    let (_, pq_sig_hex) = keyring.sign_canonical(&format!("{subpoena_ref}|{sha256_hex}|{first_stamp}|{last_stamp}"));
    let safe_sub = subpoena_ref.replace(['/', ' '], "_");
    let worm_key = format!("worm/ediscovery/{safe_sub}_{}.pdf", &sha256_hex[..12]);

    put_worm_object(
        s3,
        bucket,
        &worm_key,
        pdf_bytes,
        "application/pdf",
        &sha256_hex,
        "Kenya-EDiscovery-DualCustody-Subpoena",
    )
    .await?;

    Ok(SubpoenaBundleArtifact {
        bundle_worm_key: worm_key,
        bundle_sha256_digest: sha256_hex,
        bundle_pqc_mldsa_signature: hex::decode(&pq_sig_hex).unwrap_or_default(),
        total_bates_pages: total_pages,
        first_bates_stamp: first_stamp,
        last_bates_stamp: last_stamp,
    })
}

pub async fn build_and_persist_oais_sip(
    s3: &S3Client,
    bucket: &str,
    complaint_id: &str,
    acc_ref: &str,
    chronology_json: Vec<u8>,
    ledger_json: Vec<u8>,
    audit_json: Vec<u8>,
) -> Result<(String, String, u64), String> {
    let cid = complaint_id.to_string();
    let aref = acc_ref.to_string();

    let (raw_tar, sha256_hex) = tokio::task::spawn_blocking(move || {
        let manifest = OaisManifest {
            standard: "ISO-14721:2012-OAIS-2050",
            complaint_id: cid,
            acc_ref_number: aref,
            packaged_at_utc: Utc::now().to_rfc3339(),
            artifact_count: 3,
        };
        let manifest_bytes = serde_json::to_vec_pretty(&manifest).map_err(|e| e.to_string())?;

        let mut tar_buf = Cursor::new(Vec::with_capacity(64 * 1024));
        {
            let mut builder = Builder::new(&mut tar_buf);
            append_tar_entry(&mut builder, "manifest.json", &manifest_bytes)?;
            append_tar_entry(&mut builder, "01_legal_chronology.json", &chronology_json)?;
            append_tar_entry(&mut builder, "02_recovery_ledger.json", &ledger_json)?;
            append_tar_entry(&mut builder, "03_merkle_audit_trail.json", &audit_json)?;
            builder.finish().map_err(|e| e.to_string())?;
        }
        let bytes = tar_buf.into_inner();
        let digest = hex::encode(Sha256::digest(&bytes));
        Ok::<_, String>((bytes, digest))
    })
    .await
    .map_err(|e| format!("ERR_TASK_JOIN: {e}"))??;

    let size = raw_tar.len() as u64;
    let safe_ref = acc_ref.replace('/', "_");
    let sip_worm_key = format!("worm/oais-2050/{safe_ref}_{}.sip.tar", &sha256_hex[..12]);

    put_worm_object(
        s3,
        bucket,
        &sip_worm_key,
        raw_tar,
        "application/x-tar",
        &sha256_hex,
        "ISO-14721-OAIS-2050-Archive",
    )
    .await?;

    Ok((sip_worm_key, sha256_hex, size))
}

fn append_tar_entry<W: std::io::Write>(builder: &mut Builder<W>, path: &str, data: &[u8]) -> Result<(), String> {
    let mut header = Header::new_gnu();
    header.set_size(data.len() as u64);
    header.set_mode(0o444);
    header.set_cksum();
    builder.append_data(&mut header, path, data).map_err(|e| e.to_string())
}
