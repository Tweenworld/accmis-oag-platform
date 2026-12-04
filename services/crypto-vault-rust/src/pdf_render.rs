//! Dependency-light PDF composition for vault instruments (M-08, M-20, M-29).
//!
//! * text instruments (s.106B certificate, CoGS certificate, cover indexes, JSON appendices)
//!   laid out on A4 with standard-14 fonts;
//! * vector QR codes (crisp at any zoom, no image codec);
//! * merging already-sanitized evidence PDFs page-by-page (inherited attributes resolved);
//! * raster evidence pages (lossless Flate RGB);
//! * Bates stamping of every page, wrapping original content in `q … Q` so the stamp cannot
//!   inherit a hostile graphics state from the evidence page.

use lopdf::{dictionary, Dictionary, Document, Object, ObjectId, Stream};

const A4: (f32, f32) = (595.0, 842.0);
const MARGIN: f32 = 50.0;

#[derive(Debug, thiserror::Error)]
pub enum PdfError {
    #[error("ERR_PDF_COMPOSE: {0}")]
    Compose(String),
    #[error("ERR_PDF_EVIDENCE_UNREADABLE: {0}")]
    Evidence(String),
}

pub enum Block {
    Title(String),
    Heading(String),
    Para(String),
    Mono(String),
    Spacer,
    /// Draws a QR code encoding `payload` (byte mode) at the current cursor.
    Qr(Vec<u8>),
}

/// Latin-1 (WinAnsi-compatible) bytes; characters outside it become '?' rather than being
/// silently dropped, so the reader can see that a substitution occurred.
fn winansi(s: &str) -> Vec<u8> {
    s.chars()
        .map(|c| u8::try_from(u32::from(c)).ok().filter(|b| *b >= 0x20 || *b == b'\t').unwrap_or(b'?'))
        .collect()
}

fn wrap(text: &str, max_chars: usize) -> Vec<String> {
    let mut out = Vec::new();
    for raw_line in text.lines() {
        let mut line = String::new();
        for word in raw_line.split(' ') {
            let mut word = word.to_string();
            while word.chars().count() > max_chars {
                if !line.is_empty() {
                    out.push(std::mem::take(&mut line));
                }
                let head: String = word.chars().take(max_chars).collect();
                word = word.chars().skip(max_chars).collect();
                out.push(head);
            }
            let needed = if line.is_empty() { word.chars().count() } else { line.chars().count() + 1 + word.chars().count() };
            if needed > max_chars && !line.is_empty() {
                out.push(std::mem::take(&mut line));
            }
            if !line.is_empty() {
                line.push(' ');
            }
            line.push_str(&word);
        }
        out.push(line);
    }
    out
}

fn num(v: f32) -> Object {
    Object::Real(v)
}

pub struct PdfBuilder {
    doc: Document,
    pages_id: ObjectId,
    resources_id: ObjectId,
    bates_font_id: ObjectId,
    page_ids: Vec<ObjectId>,
    // text layout state
    ops: Vec<u8>,
    cursor_y: f32,
}

impl PdfBuilder {
    pub fn new(title: &str) -> Self {
        Self::new_at(title, chrono::Utc::now())
    }

    /// Deterministic variant: identical inputs and `created_at` yield byte-identical PDFs, which
    /// lets content-addressed WORM writes be retried idempotently (M-17).
    pub fn new_at(title: &str, created_at: chrono::DateTime<chrono::Utc>) -> Self {
        let mut doc = Document::with_version("1.7");
        let pages_id = doc.new_object_id();
        let font = |doc: &mut Document, base: &str| {
            doc.add_object(dictionary! {
                "Type" => "Font", "Subtype" => "Type1", "BaseFont" => base, "Encoding" => "WinAnsiEncoding",
            })
        };
        let f_reg = font(&mut doc, "Helvetica");
        let f_bold = font(&mut doc, "Helvetica-Bold");
        let f_mono = font(&mut doc, "Courier");
        let resources_id = doc.add_object(dictionary! {
            "Font" => dictionary! { "FR" => f_reg, "FB" => f_bold, "FM" => f_mono },
        });
        let info_id = doc.add_object(dictionary! {
            "Title" => Object::string_literal(winansi(title)),
            "Producer" => Object::string_literal("ACCMIS Sovereign Crypto Vault"),
            "CreationDate" => Object::string_literal(created_at.format("D:%Y%m%d%H%M%SZ").to_string()),
        });
        doc.trailer.set("Info", info_id);
        Self {
            doc,
            pages_id,
            resources_id,
            bates_font_id: f_mono,
            page_ids: Vec::new(),
            ops: Vec::new(),
            cursor_y: A4.1 - MARGIN,
        }
    }

    fn flush_text_page(&mut self) {
        if self.ops.is_empty() {
            return;
        }
        let content = std::mem::take(&mut self.ops);
        let content_id = self.doc.add_object(Stream::new(dictionary! {}, content));
        let page_id = self.doc.add_object(dictionary! {
            "Type" => "Page",
            "Parent" => self.pages_id,
            "MediaBox" => vec![0.into(), 0.into(), num(A4.0), num(A4.1)],
            "Contents" => content_id,
            "Resources" => self.resources_id,
        });
        self.page_ids.push(page_id);
        self.cursor_y = A4.1 - MARGIN;
    }

    fn ensure_space(&mut self, height: f32) {
        if self.cursor_y - height < MARGIN + 20.0 {
            self.flush_text_page();
        }
    }

    fn text_line(&mut self, font: &str, size: f32, line: &str) {
        let lead = size * 1.4;
        self.ensure_space(lead);
        self.cursor_y -= lead;
        let mut escaped = Vec::new();
        for b in winansi(line) {
            if matches!(b, b'(' | b')' | b'\\') {
                escaped.push(b'\\');
            }
            escaped.push(b);
        }
        self.ops.extend_from_slice(format!("BT /{font} {size} Tf {MARGIN} {:.2} Td (", self.cursor_y).as_bytes());
        self.ops.extend_from_slice(&escaped);
        self.ops.extend_from_slice(b") Tj ET\n");
    }

    fn qr(&mut self, payload: &[u8]) -> Result<(), PdfError> {
        let code = qrcode::QrCode::with_error_correction_level(payload, qrcode::EcLevel::M)
            .map_err(|e| PdfError::Compose(format!("QR encode: {e}")))?;
        let width = code.width();
        let colors = code.to_colors();
        let quiet = 4usize;
        let side = 150.0f32;
        let module = side / f32::from(u16::try_from(width + 2 * quiet).unwrap_or(u16::MAX));
        self.ensure_space(side + 10.0);
        let top = self.cursor_y - 5.0;
        let mut ops = String::from("q 0 g\n");
        for (row, chunk) in colors.chunks(width).enumerate() {
            // Run-length merge horizontal dark modules into single rectangles.
            let mut col = 0usize;
            while col < width {
                if chunk[col] == qrcode::Color::Dark {
                    let start = col;
                    while col < width && chunk[col] == qrcode::Color::Dark {
                        col += 1;
                    }
                    let x = MARGIN + module * as_f32(start + quiet);
                    let y = top - module * as_f32(row + quiet + 1);
                    ops.push_str(&format!("{x:.3} {y:.3} {:.3} {module:.3} re\n", module * as_f32(col - start)));
                } else {
                    col += 1;
                }
            }
        }
        ops.push_str("f Q\n");
        self.ops.extend_from_slice(ops.as_bytes());
        self.cursor_y = top - side - 5.0;
        Ok(())
    }

    pub fn add_blocks(&mut self, blocks: &[Block]) -> Result<(), PdfError> {
        for block in blocks {
            match block {
                Block::Title(t) => {
                    for l in wrap(t, 60) {
                        self.text_line("FB", 15.0, &l);
                    }
                    self.cursor_y -= 6.0;
                }
                Block::Heading(t) => {
                    self.cursor_y -= 4.0;
                    for l in wrap(t, 80) {
                        self.text_line("FB", 11.0, &l);
                    }
                }
                Block::Para(t) => {
                    for l in wrap(t, 95) {
                        self.text_line("FR", 10.0, &l);
                    }
                }
                Block::Mono(t) => {
                    for l in wrap(t, 88) {
                        self.text_line("FM", 9.0, &l);
                    }
                }
                Block::Spacer => self.cursor_y -= 10.0,
                Block::Qr(p) => self.qr(p)?,
            }
        }
        self.flush_text_page();
        Ok(())
    }

    /// Appends every page of an (already CDR-sanitized) PDF. Returns the number of pages added.
    pub fn append_pdf(&mut self, bytes: &[u8]) -> Result<usize, PdfError> {
        self.flush_text_page();
        let mut src = Document::load_mem(bytes).map_err(|e| PdfError::Evidence(e.to_string()))?;
        src.renumber_objects_with(self.doc.max_id + 1);
        self.doc.max_id = self.doc.max_id.max(src.max_id);

        let page_ids: Vec<ObjectId> = src.get_pages().into_values().collect();
        if page_ids.is_empty() {
            return Err(PdfError::Evidence("PDF has no pages".into()));
        }
        // Resolve inherited attributes before detaching pages from their original tree.
        let mut fixed_pages = Vec::with_capacity(page_ids.len());
        for pid in &page_ids {
            let mut dict = src
                .get_dictionary(*pid)
                .map_err(|e| PdfError::Evidence(e.to_string()))?
                .clone();
            for key in [&b"MediaBox"[..], b"CropBox", b"Resources", b"Rotate"] {
                if dict.get(key).is_err()
                    && let Some(v) = inherited(&src, *pid, key)
                {
                    dict.set(key.to_vec(), v);
                }
            }
            if dict.get(b"MediaBox").is_err() {
                dict.set("MediaBox", vec![0.into(), 0.into(), num(A4.0), num(A4.1)]);
            }
            dict.set("Parent", self.pages_id);
            fixed_pages.push((*pid, dict));
        }
        let skip: Vec<ObjectId> = src
            .objects
            .iter()
            .filter(|(_, o)| {
                o.as_dict()
                    .ok()
                    .and_then(|d| d.get(b"Type").ok())
                    .and_then(|t| t.as_name().ok())
                    .is_some_and(|n| n == b"Catalog" || n == b"Pages")
            })
            .map(|(id, _)| *id)
            .collect();
        for (id, obj) in src.objects {
            if !skip.contains(&id) {
                self.doc.objects.insert(id, obj);
            }
        }
        let added = fixed_pages.len();
        for (pid, dict) in fixed_pages {
            self.doc.objects.insert(pid, Object::Dictionary(dict));
            self.page_ids.push(pid);
        }
        Ok(added)
    }

    /// Appends a raster image as a page, fitted to A4 with margins.
    pub fn append_raster(&mut self, img: &image::DynamicImage) -> Result<(), PdfError> {
        self.flush_text_page();
        let rgb = img.to_rgb8();
        let (w, h) = rgb.dimensions();
        let mut stream = Stream::new(
            dictionary! {
                "Type" => "XObject", "Subtype" => "Image",
                "Width" => i64::from(w), "Height" => i64::from(h),
                "ColorSpace" => "DeviceRGB", "BitsPerComponent" => 8,
            },
            rgb.into_raw(),
        );
        stream.compress().map_err(|e| PdfError::Compose(format!("flate: {e}")))?;
        let img_id = self.doc.add_object(stream);
        let (avail_w, avail_h) = (A4.0 - 2.0 * MARGIN, A4.1 - 2.0 * MARGIN - 30.0);
        let (wf, hf) = (as_f32(w as usize), as_f32(h as usize));
        let scale = (avail_w / wf).min(avail_h / hf);
        let (dw, dh) = (wf * scale, hf * scale);
        let x = (A4.0 - dw) / 2.0;
        let y = MARGIN + 30.0 + (avail_h - dh);
        let content = format!("q {dw:.3} 0 0 {dh:.3} {x:.3} {y:.3} cm /Im0 Do Q\n");
        let content_id = self.doc.add_object(Stream::new(dictionary! {}, content.into_bytes()));
        let page_id = self.doc.add_object(dictionary! {
            "Type" => "Page",
            "Parent" => self.pages_id,
            "MediaBox" => vec![0.into(), 0.into(), num(A4.0), num(A4.1)],
            "Contents" => content_id,
            "Resources" => dictionary! { "XObject" => dictionary! { "Im0" => img_id } },
        });
        self.page_ids.push(page_id);
        Ok(())
    }

    /// Finalizes the document. With `bates = Some((prefix, first_number))` every page receives a
    /// `PREFIX-000123` stamp; returns `(bytes, total_pages)`.
    pub fn finish(mut self, bates: Option<(&str, u32)>) -> Result<(Vec<u8>, u32), PdfError> {
        self.flush_text_page();
        if self.page_ids.is_empty() {
            return Err(PdfError::Compose("document has no pages".into()));
        }
        if let Some((prefix, first)) = bates {
            let q_id = self.doc.add_object(Stream::new(dictionary! {}, b"q\n".to_vec()));
            for (idx, pid) in self.page_ids.clone().into_iter().enumerate() {
                let n = first + u32::try_from(idx).unwrap_or(u32::MAX - first);
                self.stamp_page(pid, q_id, &format!("{prefix}-{n:06}"))?;
            }
        }
        let count = u32::try_from(self.page_ids.len()).map_err(|_| PdfError::Compose("too many pages".into()))?;
        self.doc.objects.insert(
            self.pages_id,
            Object::Dictionary(dictionary! {
                "Type" => "Pages",
                "Kids" => self.page_ids.iter().copied().map(Object::Reference).collect::<Vec<_>>(),
                "Count" => i64::from(count),
            }),
        );
        let catalog_id = self.doc.add_object(dictionary! {
            "Type" => "Catalog",
            "Pages" => self.pages_id,
            "Lang" => Object::string_literal("en-KE"),
        });
        self.doc.trailer.set("Root", catalog_id);
        let mut buf = Vec::with_capacity(64 * 1024);
        self.doc.save_to(&mut buf).map_err(|e| PdfError::Compose(e.to_string()))?;
        Ok((buf, count))
    }

    fn stamp_page(&mut self, pid: ObjectId, q_id: ObjectId, stamp: &str) -> Result<(), PdfError> {
        let page = self.doc.get_dictionary(pid).map_err(|e| PdfError::Compose(e.to_string()))?.clone();
        let (lly, urx) = media_box(&self.doc, &page);

        // Resources: resolve (possibly indirect) dict and its Font sub-dict, add the Bates font.
        let mut resources = match page.get(b"Resources") {
            Ok(Object::Reference(r)) => self.doc.get_dictionary(*r).cloned().unwrap_or_default(),
            Ok(Object::Dictionary(d)) => d.clone(),
            _ => Dictionary::new(),
        };
        let mut fonts = match resources.get(b"Font") {
            Ok(Object::Reference(r)) => self.doc.get_dictionary(*r).cloned().unwrap_or_default(),
            Ok(Object::Dictionary(d)) => d.clone(),
            _ => Dictionary::new(),
        };
        fonts.set("FBates", self.bates_font_id);
        resources.set("Font", fonts);

        let stamp_ops = format!(
            "Q\nq BT /FBates 9 Tf 0 g {:.2} {:.2} Td ({stamp}) Tj ET Q\n",
            urx - 150.0,
            lly + 16.0
        );
        let stamp_id = self.doc.add_object(Stream::new(dictionary! {}, stamp_ops.into_bytes()));
        let mut contents: Vec<Object> = vec![Object::Reference(q_id)];
        match page.get(b"Contents") {
            Ok(Object::Reference(r)) => match self.doc.get_object(*r) {
                Ok(Object::Array(arr)) => contents.extend(arr.iter().cloned()),
                _ => contents.push(Object::Reference(*r)),
            },
            Ok(Object::Array(arr)) => contents.extend(arr.iter().cloned()),
            _ => {}
        }
        contents.push(Object::Reference(stamp_id));

        let page_mut = self
            .doc
            .get_object_mut(pid)
            .and_then(Object::as_dict_mut)
            .map_err(|e| PdfError::Compose(e.to_string()))?;
        page_mut.set("Resources", resources);
        page_mut.set("Contents", contents);
        Ok(())
    }
}

fn as_f32(v: usize) -> f32 {
    // Layout values are small (< 2^24) so this conversion is exact.
    u32::try_from(v).map(|u| u as f32).unwrap_or(f32::MAX)
}

/// Returns `(lower-left y, upper-right x)` of the page MediaBox.
fn media_box(doc: &Document, page: &Dictionary) -> (f32, f32) {
    let arr = match page.get(b"MediaBox") {
        Ok(Object::Array(a)) => a.clone(),
        Ok(Object::Reference(r)) => doc.get_object(*r).and_then(Object::as_array).cloned().unwrap_or_default(),
        _ => Vec::new(),
    };
    let f = |i: usize, d: f32| arr.get(i).and_then(|o| o.as_float().ok()).unwrap_or(d);
    (f(1, 0.0), f(2, A4.0))
}

fn inherited(doc: &Document, page: ObjectId, key: &[u8]) -> Option<Object> {
    let mut current = doc.get_dictionary(page).ok()?.get(b"Parent").ok()?.as_reference().ok()?;
    for _ in 0..64 {
        let d = doc.get_dictionary(current).ok()?;
        if let Ok(v) = d.get(key) {
            return Some(v.clone());
        }
        current = d.get(b"Parent").ok()?.as_reference().ok()?;
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn text_document_with_qr_and_bates_roundtrips() {
        let mut b = PdfBuilder::new("Test");
        b.add_blocks(&[
            Block::Title("CERTIFICATE".into()),
            Block::Para("Lorem (ipsum) \\ dolor ".repeat(40)),
            Block::Qr(b"HC1:TEST".to_vec()),
            Block::Mono("ab".repeat(200)),
        ])
        .expect("blocks");
        let (bytes, pages) = b.finish(Some(("ACC-SUB", 1))).expect("finish");
        assert!(pages >= 1);
        let doc = Document::load_mem(&bytes).expect("reparse");
        assert_eq!(doc.get_pages().len(), pages as usize);
        let first = *doc.get_pages().values().next().expect("page");
        let content = doc.get_page_content(first).expect("content");
        assert!(String::from_utf8_lossy(&content).contains("ACC-SUB-000001"));
    }

    #[test]
    fn merging_preserves_source_pages() {
        let mut inner = PdfBuilder::new("inner");
        inner.add_blocks(&[Block::Para("page one".into())]).expect("inner");
        let (inner_bytes, _) = inner.finish(None).expect("inner finish");

        let mut outer = PdfBuilder::new("outer");
        outer.add_blocks(&[Block::Title("Cover".into())]).expect("cover");
        assert_eq!(outer.append_pdf(&inner_bytes).expect("merge"), 1);
        let (bytes, pages) = outer.finish(Some(("X", 7))).expect("finish");
        assert_eq!(pages, 2);
        let doc = Document::load_mem(&bytes).expect("reparse");
        let last = *doc.get_pages().values().last().expect("page");
        let content = String::from_utf8_lossy(&doc.get_page_content(last).expect("c")).into_owned();
        assert!(content.contains("page one") && content.contains("X-000008"));
    }
}
