//! Content Disarm & Reconstruction for untrusted citizen/advocate uploads (R07, R14).
//!
//! PDFs: every object is walked recursively (dictionaries, arrays, stream dictionaries) up to a
//! fixed depth. At every level:
//! * keys that carry active content are removed (`/JS`, `/JavaScript`, `/OpenAction`, `/AA`,
//!   `/XFA`, `/EmbeddedFiles`, `/EF`, `/RichMedia*`, ...), and
//! * any action dictionary (anything with an `/S` subtype) is checked against an ALLOWLIST of
//!   inert navigation actions. `/Launch`, `/JavaScript`, `/SubmitForm`, `/ImportData`, `/URI`,
//!   `/GoToR`, `/GoToE`, `/Rendition`, ... are neutralized by clearing the whole dictionary,
//!   whether the action is inline or an indirect object (M-24, M-25).
//! * annotation subtypes that embed or launch content (`/FileAttachment`, `/Screen`,
//!   `/RichMedia`, `/Movie`, `/Sound`) are neutralized the same way.
//!
//! Images are fully decoded (with allocation limits against decompression bombs) and
//! re-encoded as PNG, which drops EXIF/GPS/XMP metadata and polyglot trailers.

use lopdf::{Document, Object};
use std::io::Cursor;

#[derive(Debug, thiserror::Error)]
pub enum CdrError {
    #[error("ERR_CDR_UNSUPPORTED_MIME: mime type {0} not permitted in evidence vault")]
    UnsupportedMime(String),
    #[error("ERR_CDR_MALFORMED_PDF: failed to parse PDF structure: {0}")]
    MalformedPdf(String),
    #[error("ERR_CDR_MALFORMED_IMAGE: failed to decode raster image: {0}")]
    MalformedImage(String),
    #[error("ERR_CDR_PDF_TOO_DEEP: object nesting exceeds {0}")]
    TooDeep(usize),
}

const MAX_DEPTH: usize = 128;
/// Upper bound on decoded raster size (bytes) — a 64 MiB PNG can otherwise expand to many GiB.
pub const MAX_DECODED_IMAGE_BYTES: u64 = 512 * 1024 * 1024;
pub const MAX_IMAGE_DIMENSION: u32 = 20_000;

const ACTIVE_KEYS: [&[u8]; 13] = [
    b"JavaScript",
    b"JS",
    b"OpenAction",
    b"AA",
    b"Launch",
    b"XFA",
    b"EmbeddedFiles",
    b"EF",
    b"RichMedia",
    b"RichMediaContent",
    b"RichMediaSettings",
    b"AcroForm",
    b"SubmitForm",
];

/// Inert, in-document navigation only. Everything else (incl. `/URI` beacons) is neutralized.
const ALLOWED_ACTIONS: [&[u8]; 3] = [b"GoTo", b"Named", b"Thread"];
/// Every action type of ISO 32000-2 Table 201. `/S` is also used by transparency groups,
/// soft masks, border styles and structure elements, so only these names identify actions.
const ACTION_TYPES: [&[u8]; 20] = [
    b"GoTo", b"GoToR", b"GoToE", b"GoToDp", b"Launch", b"Thread", b"URI", b"Sound", b"Movie",
    b"Hide", b"Named", b"SubmitForm", b"ResetForm", b"ImportData", b"JavaScript", b"SetOCGState",
    b"Rendition", b"Trans", b"GoTo3DView", b"RichMediaExecute",
];
const DANGEROUS_ANNOTS: [&[u8]; 6] = [b"FileAttachment", b"Screen", b"RichMedia", b"Movie", b"Sound", b"3D"];

/// Sanitizes untrusted uploads by stripping active scripts, launch actions, embedded payloads,
/// and camera EXIF/GPS telemetry.
pub fn disarm_and_reconstruct(mime_type: &str, raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    match mime_type.trim().to_ascii_lowercase().as_str() {
        "application/pdf" => sanitize_pdf(raw_bytes),
        "image/jpeg" | "image/jpg" | "image/png" | "image/webp" => sanitize_raster_image(raw_bytes),
        other => Err(CdrError::UnsupportedMime(other.to_string())),
    }
}

fn name_of<'a>(dict: &'a lopdf::Dictionary, key: &[u8]) -> Option<&'a [u8]> {
    dict.get(key).ok().and_then(|o| o.as_name().ok())
}

/// Returns `true` when the dictionary must be neutralized as a whole.
fn is_dangerous_dict(dict: &lopdf::Dictionary) -> bool {
    let ty = name_of(dict, b"Type");
    if ty == Some(b"StructElem".as_slice()) {
        return false; // structure roles (/S /Link, /S /Figure, ...) are not actions
    }
    match name_of(dict, b"S") {
        Some(s) if ACTION_TYPES.contains(&s) => return !ALLOWED_ACTIONS.contains(&s),
        None if ty == Some(b"Action".as_slice()) => return true, // malformed action: drop
        _ => {}
    }
    matches!(name_of(dict, b"Subtype"), Some(st) if DANGEROUS_ANNOTS.contains(&st) && ty.is_none_or(|t| t == b"Annot"))
}

fn scrub(value: &mut Object, depth: usize) -> Result<(), CdrError> {
    if depth > MAX_DEPTH {
        return Err(CdrError::TooDeep(MAX_DEPTH));
    }
    match value {
        Object::Dictionary(dict) => scrub_dict(dict, depth),
        Object::Stream(stream) => scrub_dict(&mut stream.dict, depth),
        Object::Array(items) => items.iter_mut().try_for_each(|v| scrub(v, depth + 1)),
        _ => Ok(()),
    }
}

fn scrub_dict(dict: &mut lopdf::Dictionary, depth: usize) -> Result<(), CdrError> {
    if is_dangerous_dict(dict) {
        // Clearing (rather than deleting the object) keeps every indirect reference valid while
        // leaving viewers an empty, inert dictionary.
        *dict = lopdf::Dictionary::new();
        return Ok(());
    }
    for key in ACTIVE_KEYS {
        dict.remove(key);
    }
    // `/A` and `/Next` that point at disallowed actions are cleared via the object walk; inline
    // ones are handled by recursion below.
    let keys: Vec<Vec<u8>> = dict.iter().map(|(k, _)| k.clone()).collect();
    for k in keys {
        if let Ok(v) = dict.get_mut(&k) {
            scrub(v, depth + 1)?;
        }
    }
    Ok(())
}

fn sanitize_pdf(raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    let mut doc = Document::load_mem(raw_bytes).map_err(|e| CdrError::MalformedPdf(e.to_string()))?;

    let ids: Vec<_> = doc.objects.keys().copied().collect();
    for id in ids {
        if let Ok(obj) = doc.get_object_mut(id) {
            scrub(obj, 0)?;
        }
    }
    // The trailer can also carry references; scrub it too (e.g. a hostile /Root replacement).
    for key in ACTIVE_KEYS {
        doc.trailer.remove(key);
    }

    doc.prune_objects();
    let mut out = Vec::with_capacity(raw_bytes.len());
    doc.save_to(&mut out).map_err(|e| CdrError::MalformedPdf(e.to_string()))?;
    Ok(out)
}

pub fn decode_image_limited(raw_bytes: &[u8]) -> Result<image::DynamicImage, CdrError> {
    let mut reader = image::ImageReader::new(Cursor::new(raw_bytes))
        .with_guessed_format()
        .map_err(|e| CdrError::MalformedImage(e.to_string()))?;
    let mut limits = image::Limits::default();
    limits.max_alloc = Some(MAX_DECODED_IMAGE_BYTES);
    limits.max_image_width = Some(MAX_IMAGE_DIMENSION);
    limits.max_image_height = Some(MAX_IMAGE_DIMENSION);
    reader.limits(limits);
    reader.decode().map_err(|e| CdrError::MalformedImage(e.to_string()))
}

fn sanitize_raster_image(raw_bytes: &[u8]) -> Result<Vec<u8>, CdrError> {
    let img = decode_image_limited(raw_bytes)?;
    let mut out = Cursor::new(Vec::with_capacity(raw_bytes.len()));
    img.write_to(&mut out, image::ImageFormat::Png)
        .map_err(|e| CdrError::MalformedImage(e.to_string()))?;
    Ok(out.into_inner())
}

#[cfg(test)]
mod tests {
    use super::*;
    use lopdf::{dictionary, Stream};

    fn hostile_pdf() -> Vec<u8> {
        let mut doc = Document::with_version("1.7");
        let pages_id = doc.new_object_id();
        // Indirect /Launch action referenced from a link annotation (M-24).
        let launch = doc.add_object(dictionary! { "S" => "Launch", "F" => Object::string_literal("payload.exe") });
        let content = doc.add_object(Stream::new(dictionary! {}, b"BT ET".to_vec()));
        let page = doc.add_object(dictionary! {
            "Type" => "Page",
            "Parent" => pages_id,
            "MediaBox" => vec![0.into(), 0.into(), 595.into(), 842.into()],
            "Contents" => content,
            // Inline nested JavaScript action inside an annotation array (M-25).
            "Annots" => vec![
                Object::Dictionary(dictionary! {
                    "Type" => "Annot", "Subtype" => "Link",
                    "A" => dictionary! { "S" => "JavaScript", "JS" => Object::string_literal("app.alert(1)") },
                }),
                Object::Dictionary(dictionary! { "Type" => "Annot", "Subtype" => "Link", "A" => launch }),
                Object::Dictionary(dictionary! {
                    "Type" => "Annot", "Subtype" => "Link",
                    "A" => dictionary! { "S" => "GoTo", "D" => vec![Object::Integer(0)] },
                }),
            ],
        });
        doc.objects.insert(pages_id, Object::Dictionary(dictionary! {
            "Type" => "Pages", "Kids" => vec![page.into()], "Count" => 1,
        }));
        let catalog = doc.add_object(dictionary! { "Type" => "Catalog", "Pages" => pages_id });
        doc.trailer.set("Root", catalog);
        let mut out = Vec::new();
        doc.save_to(&mut out).expect("save");
        out
    }

    #[test]
    fn neutralizes_launch_and_nested_javascript_but_keeps_goto() {
        let clean = disarm_and_reconstruct("application/pdf", &hostile_pdf()).expect("sanitize");
        let text = String::from_utf8_lossy(&clean);
        assert!(!text.contains("/Launch"), "launch action by subtype must be removed");
        assert!(!text.contains("payload.exe"));
        assert!(!text.contains("/JavaScript") && !text.contains("app.alert"), "nested JS must be removed");
        assert!(text.contains("/GoTo"), "benign navigation must survive");
        Document::load_mem(&clean).expect("sanitized PDF still parses");
    }

    #[test]
    fn rejects_unsupported_mime() {
        assert!(matches!(disarm_and_reconstruct("text/html", b"<x>"), Err(CdrError::UnsupportedMime(_))));
    }
}
