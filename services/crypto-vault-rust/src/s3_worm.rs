use aws_sdk_s3::{error::SdkError, primitives::ByteStream, Client as S3Client};
use std::time::Duration;

const S3_OP_TIMEOUT: Duration = Duration::from_secs(15);
const S3_CONTROL_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug, thiserror::Error)]
pub enum StorageError {
    #[error("ERR_WORM_OBJECT_NOT_FOUND: {0}")]
    NotFound(String),
    #[error("ERR_WORM_OBJECT_TOO_LARGE: {0}")]
    TooLarge(String),
    /// Transient: timeouts, connection failures, 5xx. Callers should map this to UNAVAILABLE.
    #[error("ERR_SEAWEEDFS_UNAVAILABLE: {0}")]
    Unavailable(String),
    /// An object already exists at a content-addressed key with different content.
    #[error("ERR_WORM_KEY_CONFLICT: {0}")]
    Conflict(String),
}

impl From<StorageError> for tonic::Status {
    fn from(e: StorageError) -> Self {
        match e {
            StorageError::NotFound(_) => tonic::Status::not_found(e.to_string()),
            StorageError::TooLarge(_) => tonic::Status::resource_exhausted(e.to_string()),
            StorageError::Unavailable(_) => tonic::Status::unavailable(e.to_string()),
            StorageError::Conflict(_) => tonic::Status::aborted(e.to_string()),
        }
    }
}

fn timeout_err(op: &str, key: &str, t: Duration) -> StorageError {
    StorageError::Unavailable(format!("{op} exceeded {}s for {key}", t.as_secs()))
}

/// Idempotently ensures the WORM bucket exists. Returns an error (instead of silently
/// succeeding) when the bucket is absent and cannot be created, so readiness stays false and
/// the background initializer keeps retrying (M-16, M-23).
pub async fn ensure_worm_bucket(s3: &S3Client, bucket: &str) -> Result<(), StorageError> {
    let head = tokio::time::timeout(S3_CONTROL_TIMEOUT, s3.head_bucket().bucket(bucket).send())
        .await
        .map_err(|_| timeout_err("head_bucket", bucket, S3_CONTROL_TIMEOUT))?;
    match head {
        Ok(_) => return Ok(()),
        Err(SdkError::ServiceError(se)) if se.err().is_not_found() => {}
        Err(SdkError::ServiceError(se)) if se.raw().status().as_u16() == 404 => {}
        Err(e) => return Err(StorageError::Unavailable(format!("head_bucket: {e}"))),
    }
    let created = tokio::time::timeout(S3_CONTROL_TIMEOUT, s3.create_bucket().bucket(bucket).send())
        .await
        .map_err(|_| timeout_err("create_bucket", bucket, S3_CONTROL_TIMEOUT))?;
    match created {
        Ok(_) => Ok(()),
        // Lost a creation race with another replica: the bucket exists, which is what we want.
        Err(SdkError::ServiceError(se))
            if se.err().is_bucket_already_owned_by_you() || se.err().is_bucket_already_exists() =>
        {
            Ok(())
        }
        Err(e) => Err(StorageError::Unavailable(format!("create_bucket: {e}"))),
    }
}

/// Returns the stored `sha256` user-metadata of an object, or `None` when it does not exist.
pub async fn head_worm_object_sha256(s3: &S3Client, bucket: &str, key: &str) -> Result<Option<String>, StorageError> {
    let head = tokio::time::timeout(S3_CONTROL_TIMEOUT, s3.head_object().bucket(bucket).key(key).send())
        .await
        .map_err(|_| timeout_err("head_object", key, S3_CONTROL_TIMEOUT))?;
    match head {
        Ok(out) => Ok(Some(out.metadata().and_then(|m| m.get("sha256")).cloned().unwrap_or_default())),
        Err(SdkError::ServiceError(se)) if se.err().is_not_found() || se.raw().status().as_u16() == 404 => Ok(None),
        Err(e) => Err(StorageError::Unavailable(format!("head_object {key}: {e}"))),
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
) -> Result<(), StorageError> {
    put_worm_stream(s3, bucket, key, ByteStream::from(bytes), content_type, sha256_hex, statute_tag, S3_OP_TIMEOUT).await
}

#[allow(clippy::too_many_arguments)]
pub async fn put_worm_stream(
    s3: &S3Client,
    bucket: &str,
    key: &str,
    body: ByteStream,
    content_type: &str,
    sha256_hex: &str,
    statute_tag: &str,
    timeout: Duration,
) -> Result<(), StorageError> {
    tokio::time::timeout(
        timeout,
        s3.put_object()
            .bucket(bucket)
            .key(key)
            .body(body)
            .content_type(content_type)
            .metadata("sha256", sha256_hex)
            .metadata("statutory-basis", statute_tag)
            .send(),
    )
    .await
    .map_err(|_| timeout_err("put_object", key, timeout))?
    .map_err(|e| StorageError::Unavailable(format!("put_object {key}: {e}")))?;
    Ok(())
}

/// Retry-safe write for content-addressed keys: if the object already exists with the same
/// SHA-256 metadata the write is a no-op, so a retried seal converges instead of duplicating
/// or failing on WORM retention (M-17). A different digest at the same key is a conflict.
pub async fn put_worm_object_idempotent(
    s3: &S3Client,
    bucket: &str,
    key: &str,
    bytes: Vec<u8>,
    content_type: &str,
    sha256_hex: &str,
    statute_tag: &str,
) -> Result<(), StorageError> {
    match head_worm_object_sha256(s3, bucket, key).await? {
        Some(existing) if existing == sha256_hex => Ok(()),
        Some(existing) => Err(StorageError::Conflict(format!("{key} holds sha256={existing}"))),
        None => put_worm_object(s3, bucket, key, bytes, content_type, sha256_hex, statute_tag).await,
    }
}

/// Create-only write (`If-None-Match: *`). Returns `Ok(false)` when another writer already
/// committed the key (HTTP 412), letting the caller adopt the existing object instead of
/// overwriting a commit point. Backends that ignore the precondition still get a plain PUT.
pub async fn put_worm_object_if_absent(
    s3: &S3Client,
    bucket: &str,
    key: &str,
    bytes: Vec<u8>,
    content_type: &str,
    sha256_hex: &str,
    statute_tag: &str,
) -> Result<bool, StorageError> {
    let res = tokio::time::timeout(
        S3_OP_TIMEOUT,
        s3.put_object()
            .bucket(bucket)
            .key(key)
            .if_none_match("*")
            .body(ByteStream::from(bytes))
            .content_type(content_type)
            .metadata("sha256", sha256_hex)
            .metadata("statutory-basis", statute_tag)
            .send(),
    )
    .await
    .map_err(|_| timeout_err("put_object", key, S3_OP_TIMEOUT))?;
    match res {
        Ok(_) => Ok(true),
        Err(SdkError::ServiceError(se)) if matches!(se.raw().status().as_u16(), 409 | 412) => Ok(false),
        Err(e) => Err(StorageError::Unavailable(format!("put_object {key}: {e}"))),
    }
}

/// Reads an object, refusing anything larger than `max_bytes` before buffering it.
pub async fn get_worm_object_bounded(
    s3: &S3Client,
    bucket: &str,
    key: &str,
    max_bytes: usize,
) -> Result<Vec<u8>, StorageError> {
    let resp = tokio::time::timeout(S3_OP_TIMEOUT, s3.get_object().bucket(bucket).key(key).send())
        .await
        .map_err(|_| timeout_err("get_object", key, S3_OP_TIMEOUT))?
        .map_err(|e| match &e {
            SdkError::ServiceError(se) if se.err().is_no_such_key() || se.raw().status().as_u16() == 404 => {
                StorageError::NotFound(key.to_string())
            }
            _ => StorageError::Unavailable(format!("get_object {key}: {e}")),
        })?;

    let declared = resp.content_length().and_then(|l| usize::try_from(l).ok()).unwrap_or(0);
    if declared > max_bytes {
        return Err(StorageError::TooLarge(format!("{key} is {declared} bytes (limit {max_bytes})")));
    }
    let collected = tokio::time::timeout(S3_OP_TIMEOUT, resp.body.collect())
        .await
        .map_err(|_| timeout_err("body read", key, S3_OP_TIMEOUT))?
        .map_err(|e| StorageError::Unavailable(format!("body {key}: {e}")))?;
    let bytes = collected.into_bytes();
    if bytes.len() > max_bytes {
        return Err(StorageError::TooLarge(format!("{key} exceeds {max_bytes} bytes")));
    }
    Ok(bytes.to_vec())
}
