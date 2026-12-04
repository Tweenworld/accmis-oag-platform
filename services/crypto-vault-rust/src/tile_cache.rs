use aws_sdk_s3::Client as S3Client;
use image::RgbaImage;
use std::{
    collections::{BTreeMap, HashMap},
    sync::{Arc, Mutex},
    time::{Duration, Instant},
};
use tokio::sync::OnceCell;

const MAX_CACHED_DOCS: usize = 32;
const CACHE_TTL: Duration = Duration::from_secs(300);

type SharedSlot = Arc<OnceCell<Arc<RgbaImage>>>;

struct CacheEntry {
    expires_at: Instant,
    generation: u64,
    slot: SharedSlot,
}

struct CacheState {
    next_gen: u64,
    map: HashMap<Arc<str>, CacheEntry>,
    order: BTreeMap<u64, Arc<str>>,
}

pub struct DecodedDocCache {
    state: Mutex<CacheState>,
}

impl DecodedDocCache {
    pub fn new() -> Self {
        Self {
            state: Mutex::new(CacheState {
                next_gen: 0,
                map: HashMap::with_capacity(MAX_CACHED_DOCS),
                order: BTreeMap::new(),
            }),
        }
    }

    pub async fn get_or_fetch(
        &self,
        s3: &S3Client,
        bucket: &str,
        worm_key: &str,
    ) -> Option<Arc<RgbaImage>> {
        let now = Instant::now();
        let key_arc: Arc<str> = Arc::from(worm_key);
        let (slot, entry_gen): (SharedSlot, u64) = {
            let mut guard = self.state.lock().unwrap_or_else(|e| e.into_inner());
            guard.next_gen = guard.next_gen.wrapping_add(1);
            let g = guard.next_gen;

            if let Some(entry) = guard.map.get_mut(&key_arc) {
                if entry.expires_at > now {
                    let old_gen = entry.generation;
                    entry.generation = g;
                    let cloned = Arc::clone(&entry.slot);
                    guard.order.remove(&old_gen);
                    guard.order.insert(g, Arc::clone(&key_arc));
                    (cloned, g)
                } else {
                    let old_gen = entry.generation;
                    guard.order.remove(&old_gen);
                    guard.map.remove(&key_arc);
                    Self::insert_fresh(&mut guard, Arc::clone(&key_arc), now, g)
                }
            } else {
                while guard.map.len() >= MAX_CACHED_DOCS {
                    if let Some((_, oldest_key)) = guard.order.pop_first() {
                        guard.map.remove(&oldest_key);
                    }
                }
                Self::insert_fresh(&mut guard, Arc::clone(&key_arc), now, g)
            }
        };

        let init_res = slot
            .get_or_try_init(|| async {
                let resp = tokio::time::timeout(
                    Duration::from_secs(10),
                    s3.get_object().bucket(bucket).key(worm_key).send(),
                )
                .await
                .map_err(|_| ())?
                .map_err(|_| ())?;

                let bytes = resp.body.collect().await.map_err(|_| ())?.into_bytes();
                tokio::task::spawn_blocking(move || {
                    image::load_from_memory(&bytes)
                        .map(|im| Arc::new(im.to_rgba8()))
                        .map_err(|_| ())
                })
                .await
                .map_err(|_| ())?
            })
            .await;

        match init_res {
            Ok(img) => Some(Arc::clone(img)),
            Err(()) => {
                // Evict failed slot immediately so transient S3 blips never poison the cache
                let mut guard = self.state.lock().unwrap_or_else(|e| e.into_inner());
                if let Some(e) = guard.map.get(&key_arc)
                    && e.generation == entry_gen
                {
                    guard.order.remove(&entry_gen);
                    guard.map.remove(&key_arc);
                }
                None
            }
        }
    }

    fn insert_fresh(
        guard: &mut CacheState,
        key: Arc<str>,
        now: Instant,
        g: u64,
    ) -> (SharedSlot, u64) {
        let fresh = Arc::new(OnceCell::new());
        guard.map.insert(
            Arc::clone(&key),
            CacheEntry {
                expires_at: now + CACHE_TTL,
                generation: g,
                slot: Arc::clone(&fresh),
            },
        );
        guard.order.insert(g, key);
        (fresh, g)
    }
}
