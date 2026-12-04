use lopdf::Document;
use std::io::Cursor;

/// Safe DropGuard (#![forbid(unsafe_code)]) that overwrites sensitive raw evidence
/// buffers with zeros on drop using black_box to prevent dead-store elimination.
pub struct ZeroingBuffer(pub Vec<u8>);

impl Drop for ZeroingBuffer {
    fn drop(&mut self) {
        self.0.fill(0);
        std::hint::black_box(&self.0);
    }
}

#[derive(Debug, thiserror::Error)]
pub enum CdrError {
    #[error("ERR_CDR_UNSUPPORTED_MIME: mime type {0} not permitted in evidence vault")]
    UnsupportedMime(String),
    #[error("ERR_CDR_MALFORMED_PDF: failed to parse PDF structure: {0}")]
    MalformedPdf(String),
    #[error("ERR_CDR_MALFORMED_IMAGE: failed to decode raster image: {0}")]
    MalformedImage(String),
}

/// Sanitizes untrusted citizen/advocate uploads by stripping active scripts,
/// launch actions, and camera EXIF/GPS telemetry (R07, R14).
pub fn disarm_and_reconstruct(mime_type: &str, raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    match mime_type.trim().to_ascii_lowercase().as_str() {
        "application/pdf" => sanitize_pdf(raw_bytes),
        "image/jpeg" | "image/jpg" | "image/png" | "image/webp" => sanitize_raster_image(raw_bytes),
        other => Err(CdrError::UnsupportedMime(other.to_string())),
    }
}

fn sanitize_pdf(raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    let mut doc = Document::load_mem(raw_bytes)
        .map_err(|e| CdrError::MalformedPdf(e.to_string()))?;

    const DANGEROUS_KEYS: [&[u8]; 7] = [
        b"JavaScript",
        b"JS",
        b"OpenAction",
        b"AA",
        b"Launch",
        b"RichMedia",
        b"EmbeddedFiles",
    ];

    let object_ids: Vec<_> = doc.objects.keys().copied().collect();
    for id in object_ids {
        if let Ok(obj) = doc.get_object_mut(id)
            && let Ok(dict) = obj.as_dict_mut()
        {
            for key in DANGEROUS_KEYS {
                dict.remove(key);
            }
        }
    }

    doc.prune_objects();
    let mut out = Vec::with_capacity(raw_bytes.len());
    doc.save_to(&mut out)
        .map_err(|e| CdrError::MalformedPdf(e.to_string()))?;
    Ok(out)
}

fn sanitize_raster_image(raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    // Re-encoding pixels into clean PNG drops all EXIF, GPS, XMP, and polyglot trailer payloads.
    let img = image::load_from_memory(raw_bytes)
        .map_err(|e| CdrError::MalformedImage(e.to_string()))?;
    let mut out = Cursor::new(Vec::with_capacity(raw_bytes.len()));
    img.write_to(&mut out, image::ImageFormat::Png)
        .map_err(|e| CdrError::MalformedImage(e.to_string()))?;
    Ok(out.into_inner())
}
