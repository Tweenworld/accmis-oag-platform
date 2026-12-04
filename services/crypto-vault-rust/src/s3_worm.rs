use aws_sdk_s3::{primitives::ByteStream, Client as S3Client};
use std::time::Duration;

const S3_OP_TIMEOUT: Duration = Duration::from_secs(15);

/// Idempotently creates the SeaweedFS WORM bucket on startup so the first
/// SealEvidence or CoGS upload never fails with NoSuchBucket on a fresh cluster.
pub async fn ensure_worm_bucket(s3: &S3Client, bucket: &str) {
    let head = tokio::time::timeout(
        Duration::from_secs(5),
        s3.head_bucket().bucket(bucket).send(),
    )
    .await;

    if !matches!(head, Ok(Ok(_))) {
        let _ = tokio::time::timeout(
            Duration::from_secs(5),
            s3.create_bucket().bucket(bucket).send(),
        )
        .await;
    }
}

pub async fn put_worm_object(
    s3: &S3Client,
    bucket: &str,
    key: &str,
    bytes: Vec<u8>,
    content_type: &str,
    sha256_hex: &str,
    statute_tag: &str,
) -> Result<(), String> {
    tokio::time::timeout(
        S3_OP_TIMEOUT,
        s3.put_object()
            .bucket(bucket)
            .key(key)
            .body(ByteStream::from(bytes))
            .content_type(content_type)
            .metadata("sha256", sha256_hex)
            .metadata("statutory-basis", statute_tag)
            .send(),
    )
    .await
    .map_err(|_| format!("ERR_SEAWEEDFS_TIMEOUT: put_object exceeded {}s for {key}", S3_OP_TIMEOUT.as_secs()))?
    .map_err(|e| format!("ERR_SEAWEEDFS_PUT: {e}"))?;

    Ok(())
}

pub async fn get_worm_object(s3: &S3Client, bucket: &str, key: &str) -> Result<Vec<u8>, String> {
    let resp = tokio::time::timeout(
        S3_OP_TIMEOUT,
        s3.get_object().bucket(bucket).key(key).send(),
    )
    .await
    .map_err(|_| format!("ERR_SEAWEEDFS_TIMEOUT: get_object exceeded {}s for {key}", S3_OP_TIMEOUT.as_secs()))?
    .map_err(|e| format!("ERR_SEAWEEDFS_GET: {e}"))?;

    let collected = tokio::time::timeout(S3_OP_TIMEOUT, resp.body.collect())
        .await
        .map_err(|_| format!("ERR_SEAWEEDFS_TIMEOUT: body read exceeded {}s for {key}", S3_OP_TIMEOUT.as_secs()))?
        .map_err(|e| format!("ERR_SEAWEEDFS_BODY: {e}"))?;

    Ok(collected.into_bytes().to_vec())
}
