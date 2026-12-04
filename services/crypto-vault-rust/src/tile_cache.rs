//! Decoded-page cache for DLP tiles (R29; M-11, M-28).
//!
//! * PDF pages are rasterized with `hayro` (pure Rust, `#![forbid(unsafe_code)]`); raster
//!   evidence is decoded with allocation limits. Fetch/decode failures are returned to the
//!   caller as errors — never as a blank "successful" tile.
//! * The cache is bounded by DECODED BYTES (LRU), not entry count. Pages larger than the
//!   budget are rendered but never cached. Decoding concurrency is capped so simultaneous
//!   misses cannot multiply peak memory.
//! * Decoded pixels and fetched bytes are zeroed when dropped.

use crate::{cdr_sanitizer, s3_worm, sec106b_sealer::MAX_SANITIZED_BYTES};
use aws_sdk_s3::Client as S3Client;
use image::RgbaImage;
use std::{
    collections::{BTreeMap, HashMap},
    sync::{Arc, Mutex},
    time::{Duration, Instant},
};
use tokio::sync::{OnceCell, Semaphore};
use zeroize::{Zeroize, Zeroizing};

const CACHE_TTL: Duration = Duration::from_secs(300);
/// A4 at ~300 dpi is ~8.7 MP; cap rasterization at 16 MP (64 MiB RGBA) per page.
const MAX_PAGE_PIXELS: f32 = 16_000_000.0;
const MAX_RENDER_SCALE: f32 = 2.0;
const MAX_CONCURRENT_DECODES: usize = 2;

#[derive(Debug, thiserror::Error, Clone)]
pub enum TileError {
    #[error("ERR_TILE_SOURCE_NOT_FOUND: {0}")]
    NotFound(String),
    #[error("ERR_TILE_SOURCE_UNAVAILABLE: {0}")]
    Unavailable(String),
    #[error("ERR_TILE_SOURCE_UNDECODABLE: {0}")]
    Undecodable(String),
    #[error("ERR_TILE_PAGE_OUT_OF_RANGE: page {0} of {1}")]
    PageOutOfRange(i32, u32),
    #[error("ERR_TILE_SOURCE_FORBIDDEN: {0}")]
    Forbidden(String),
}

impl From<TileError> for tonic::Status {
    fn from(e: TileError) -> Self {
        match e {
            TileError::NotFound(_) => tonic::Status::not_found(e.to_string()),
            TileError::Unavailable(_) => tonic::Status::unavailable(e.to_string()),
            TileError::Undecodable(_) => tonic::Status::failed_precondition(e.to_string()),
            TileError::PageOutOfRange(..) => tonic::Status::out_of_range(e.to_string()),
            TileError::Forbidden(_) => tonic::Status::permission_denied(e.to_string()),
        }
    }
}

pub struct RenderedPage {
    pub image: RgbaImage,
    pub total_pages: u32,
}

impl RenderedPage {
    fn byte_size(&self) -> usize {
        self.image.as_raw().len()
    }
}

impl Drop for RenderedPage {
    fn drop(&mut self) {
        let buf: &mut [u8] = &mut self.image;
        buf.zeroize();
    }
}

type Slot = Arc<OnceCell<Arc<RenderedPage>>>;

struct Entry {
    expires_at: Instant,
    generation: u64,
    bytes: usize,
    slot: Slot,
}

struct State {
    next_gen: u64,
    total_bytes: usize,
    map: HashMap<Arc<str>, Entry>,
    lru: BTreeMap<u64, Arc<str>>,
}

impl State {
    fn remove(&mut self, key: &Arc<str>) {
        if let Some(e) = self.map.remove(key) {
            self.lru.remove(&e.generation);
            self.total_bytes = self.total_bytes.saturating_sub(e.bytes);
        }
    }

    fn evict_until(&mut self, budget: usize, keep: &Arc<str>) {
        let mut cursor = 0u64;
        while self.total_bytes > budget {
            let Some((&g, k)) = self.lru.range(cursor..).next() else { break };
            cursor = g + 1;
            if k == keep {
                continue;
            }
            let k = Arc::clone(k);
            self.remove(&k);
        }
    }
}

pub struct DecodedDocCache {
    budget_bytes: usize,
    state: Mutex<State>,
    decode_permits: Semaphore,
}

/// Only sealed vault artifacts may be rendered (never seal records, SIPs, bundles, etc.).
pub fn renderable_key(key: &str) -> bool {
    !key.contains("..")
        && ((key.starts_with("worm/evidence/") && key.ends_with(".bin"))
            || (key.starts_with("worm/s106b-certs/") && key.ends_with(".pdf"))
            || (key.starts_with("worm/cogs/") && key.ends_with(".pdf")))
}

pub fn rasterize(bytes: &[u8], page_number: i32) -> Result<RenderedPage, TileError> {
    if bytes.starts_with(b"%PDF-") {
        return rasterize_pdf(bytes, page_number);
    }
    if page_number != 1 {
        return Err(TileError::PageOutOfRange(page_number, 1));
    }
    let img = cdr_sanitizer::decode_image_limited(bytes).map_err(|e| TileError::Undecodable(e.to_string()))?;
    Ok(RenderedPage { image: img.to_rgba8(), total_pages: 1 })
}

fn rasterize_pdf(bytes: &[u8], page_number: i32) -> Result<RenderedPage, TileError> {
    use hayro::hayro_interpret::InterpreterSettings;
    use hayro::hayro_syntax::Pdf;
    use hayro::vello_cpu::color::palette::css::WHITE;

    let pdf = Pdf::new(bytes.to_vec()).map_err(|e| TileError::Undecodable(format!("PDF: {e:?}")))?;
    let pages = pdf.pages();
    let total = u32::try_from(pages.len()).unwrap_or(u32::MAX);
    let idx = usize::try_from(page_number.saturating_sub(1)).map_err(|_| TileError::PageOutOfRange(page_number, total))?;
    let page = pages.get(idx).ok_or(TileError::PageOutOfRange(page_number, total))?;

    let (w, h) = page.render_dimensions();
    if !(w.is_finite() && h.is_finite()) || w <= 0.0 || h <= 0.0 {
        return Err(TileError::Undecodable("page has no drawable area".into()));
    }
    let scale = (MAX_PAGE_PIXELS / (w * h)).sqrt().min(MAX_RENDER_SCALE);
    // vello_cpu pixmaps are u16-dimensioned; keep both sides within bounds.
    let scale = scale.min(65_000.0 / w.max(h));
    let pixmap = hayro::render(
        page,
        &hayro::RenderCache::new(),
        &InterpreterSettings::default(),
        &hayro::RenderSettings::default(),
        &hayro::PixmapSettings { x_scale: scale, y_scale: scale, bg_color: WHITE },
    );
    let (pw, ph) = (u32::from(pixmap.width()), u32::from(pixmap.height()));
    // Opaque white background => premultiplied RGBA equals straight RGBA.
    let raw = pixmap.data_as_u8_slice().to_vec();
    let image = RgbaImage::from_raw(pw, ph, raw).ok_or_else(|| TileError::Undecodable("pixmap size mismatch".into()))?;
    Ok(RenderedPage { image, total_pages: total })
}

impl DecodedDocCache {
    pub fn new(budget_bytes: usize) -> Self {
        Self {
            budget_bytes,
            state: Mutex::new(State { next_gen: 0, total_bytes: 0, map: HashMap::new(), lru: BTreeMap::new() }),
            decode_permits: Semaphore::new(MAX_CONCURRENT_DECODES),
        }
    }

    pub async fn get_or_render(
        &self,
        s3: &S3Client,
        bucket: &str,
        worm_key: &str,
        page_number: i32,
    ) -> Result<Arc<RenderedPage>, TileError> {
        if !renderable_key(worm_key) {
            return Err(TileError::Forbidden(worm_key.to_string()));
        }
        let now = Instant::now();
        let cache_key: Arc<str> = Arc::from(format!("{worm_key}#{page_number}"));
        let (slot, generation) = {
            let mut st = self.state.lock().unwrap_or_else(|e| e.into_inner());
            st.next_gen = st.next_gen.wrapping_add(1);
            let g = st.next_gen;
            let live = st.map.get(&cache_key).filter(|e| e.expires_at > now).map(|e| (Arc::clone(&e.slot), e.generation));
            match live {
                Some((slot, old)) => {
                    st.lru.remove(&old);
                    st.lru.insert(g, Arc::clone(&cache_key));
                    if let Some(e) = st.map.get_mut(&cache_key) {
                        e.generation = g;
                    }
                    (slot, g)
                }
                None => {
                    st.remove(&cache_key);
                    let slot: Slot = Arc::new(OnceCell::new());
                    st.map.insert(
                        Arc::clone(&cache_key),
                        Entry { expires_at: now + CACHE_TTL, generation: g, bytes: 0, slot: Arc::clone(&slot) },
                    );
                    st.lru.insert(g, Arc::clone(&cache_key));
                    (slot, g)
                }
            }
        };

        let result = slot
            .get_or_try_init(|| async {
                let _permit = self
                    .decode_permits
                    .acquire()
                    .await
                    .map_err(|_| TileError::Unavailable("decoder shutting down".into()))?;
                let bytes = Zeroizing::new(
                    s3_worm::get_worm_object_bounded(s3, bucket, worm_key, MAX_SANITIZED_BYTES)
                        .await
                        .map_err(|e| match e {
                            s3_worm::StorageError::NotFound(k) => TileError::NotFound(k),
                            other => TileError::Unavailable(other.to_string()),
                        })?,
                );
                tokio::task::spawn_blocking(move || rasterize(&bytes, page_number).map(Arc::new))
                    .await
                    .map_err(|e| TileError::Unavailable(format!("render task: {e}")))?
            })
            .await
            .cloned();

        let mut st = self.state.lock().unwrap_or_else(|e| e.into_inner());
        match &result {
            Ok(page) => {
                let size = page.byte_size();
                let same_entry = st.map.get(&cache_key).is_some_and(|e| e.generation == generation);
                if same_entry {
                    if size > self.budget_bytes {
                        st.remove(&cache_key); // too large to cache; caller still gets the page
                    } else {
                        let prev = st.map.get(&cache_key).map(|e| e.bytes).unwrap_or(0);
                        if prev == 0 {
                            if let Some(e) = st.map.get_mut(&cache_key) {
                                e.bytes = size;
                            }
                            st.total_bytes += size;
                        }
                        st.evict_until(self.budget_bytes, &cache_key);
                    }
                }
            }
            Err(_) => {
                // Never cache failures: transient storage errors must not poison the cache.
                if st.map.get(&cache_key).is_some_and(|e| e.generation == generation) {
                    st.remove(&cache_key);
                }
            }
        }
        result
    }

    #[cfg(test)]
    fn resident_bytes(&self) -> usize {
        self.state.lock().unwrap_or_else(|e| e.into_inner()).total_bytes
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pdf_render::{Block, PdfBuilder};

    #[test]
    fn renders_real_pdf_pages_instead_of_blank_placeholders() {
        let mut b = PdfBuilder::new("t");
        b.add_blocks(&[Block::Title("PAGE ONE".into())]).expect("blocks");
        let (pdf, _) = b.finish(None).expect("pdf");
        let page = rasterize(&pdf, 1).expect("rasterize");
        assert_eq!(page.total_pages, 1);
        let ink = page.image.pixels().filter(|p| p.0[0] < 128).count();
        assert!(ink > 50, "title text must produce dark pixels, got {ink}");
        assert!(matches!(rasterize(&pdf, 2), Err(TileError::PageOutOfRange(2, 1))));
    }

    #[test]
    fn undecodable_sources_are_errors() {
        assert!(matches!(rasterize(b"not an image", 1), Err(TileError::Undecodable(_))));
    }

    #[test]
    fn only_vault_artifacts_are_renderable() {
        assert!(renderable_key("worm/evidence/ACC_2026_00417/ev/abc.bin"));
        assert!(!renderable_key("worm/evidence/ACC_2026_00417/ev/abc.bin.seal.json"));
        assert!(!renderable_key("worm/ediscovery/x.pdf"));
        assert!(!renderable_key("worm/evidence/../oais-2050/x.bin"));
    }

    #[test]
    fn byte_budget_evicts_least_recently_used() {
        let cache = DecodedDocCache::new(100);
        let mut st = cache.state.lock().expect("lock");
        for (i, bytes) in [(1u64, 60usize), (2, 60)] {
            let k: Arc<str> = Arc::from(format!("k{i}"));
            st.map.insert(Arc::clone(&k), Entry { expires_at: Instant::now() + CACHE_TTL, generation: i, bytes, slot: Arc::new(OnceCell::new()) });
            st.lru.insert(i, k);
            st.total_bytes += bytes;
        }
        let keep: Arc<str> = Arc::from("k2");
        st.evict_until(100, &keep);
        assert!(st.map.contains_key("k2") && !st.map.contains_key("k1"));
        assert_eq!(st.total_bytes, 60);
        drop(st);
        assert_eq!(cache.resident_bytes(), 60);
    }
}
