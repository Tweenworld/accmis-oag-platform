use regex::{Captures, Regex};
use std::sync::LazyLock;

// Single-pass alternation regex eliminates 3 sequential passes and intermediate String allocations.
static KENYAN_PII_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(
        r"(?P<phone>\b(?:\+254|254|0)(?:7|1)\d{8}\b)|(?P<kra>\b[AP]\d{9}[A-Z]\b)|(?P<nid>\b\d{7,8}\b)",
    )
    .expect("valid combined Kenyan PII regex")
});

#[derive(Debug, Clone)]
pub struct CountyMetricBucket {
    pub county_code: i32,
    pub county_name: String,
    pub office_region_id: String,
    pub raw_complaint_count: i64,
    pub raw_recovered_kes: String,
}

#[derive(Debug, Clone)]
pub struct ScrubbedCountyMetric {
    pub county_code: i32,
    pub county_name: String,
    pub office_region_id: String,
    pub complaint_count: i64,
    pub total_recovered_kes: String,
    pub suppressed: bool,
}

/// Applies primary AND complementary k-anonymity suppression (k >= 5) so small-county
/// victims cannot be re-identified via national total subtraction (KDPA 2019, R05).
pub fn scrub_county_k_anonymity(
    buckets: &[CountyMetricBucket],
    k_threshold: i32,
) -> (Vec<ScrubbedCountyMetric>, i32) {
    let k = i64::from(k_threshold.max(5));
    let mut suppressed = vec![false; buckets.len()];
    let mut primary_suppressed_count = 0usize;

    for (idx, b) in buckets.iter().enumerate() {
        if b.raw_complaint_count > 0 && b.raw_complaint_count < k {
            suppressed[idx] = true;
            primary_suppressed_count += 1;
        }
    }

    if primary_suppressed_count == 1
        && let Some((comp_idx, _)) = buckets
            .iter()
            .enumerate()
            .filter(|(i, b)| !suppressed[*i] && b.raw_complaint_count > 0)
            .min_by_key(|(_, b)| b.raw_complaint_count)
    {
        suppressed[comp_idx] = true;
    }

    let mut total_suppressed = 0i32;
    let out = buckets
        .iter()
        .enumerate()
        .map(|(i, b)| {
            if suppressed[i] {
                total_suppressed += 1;
                ScrubbedCountyMetric {
                    county_code: b.county_code,
                    county_name: b.county_name.clone(),
                    office_region_id: b.office_region_id.clone(),
                    complaint_count: 0,
                    total_recovered_kes: "0.00".to_string(),
                    suppressed: true,
                }
            } else {
                ScrubbedCountyMetric {
                    county_code: b.county_code,
                    county_name: b.county_name.clone(),
                    office_region_id: b.office_region_id.clone(),
                    complaint_count: b.raw_complaint_count,
                    total_recovered_kes: b.raw_recovered_kes.clone(),
                    suppressed: false,
                }
            }
        })
        .collect();

    (out, total_suppressed)
}

/// Strips Kenyan MSISDNs, National IDs, and KRA PINs in a single regex pass (R05).
pub fn redact_kenyan_pii(text: &str) -> (String, i32) {
    let mut count = 0i32;
    let out = KENYAN_PII_RE.replace_all(text, |caps: &Captures| {
        count += 1;
        if caps.name("phone").is_some() {
            "[REDACTED_PHONE]"
        } else if caps.name("kra").is_some() {
            "[REDACTED_KRA_PIN]"
        } else {
            "[REDACTED_ID]"
        }
    });
    (out.into_owned(), count)
}

/// Masks Witness Protection Act (Cap 79) informant terms behind sealed INF-YYYY-XXX tokens (R28).
pub fn redact_whistleblower_terms(
    token: &str,
    raw_text: &str,
    sensitive_terms: &[String],
) -> (String, i32) {
    let mut redacted = raw_text.to_string();
    let mut replacements = 0i32;
    for term in sensitive_terms {
        let clean = term.trim();
        if clean.is_empty() {
            continue;
        }
        let matches = redacted.matches(clean).count() as i32;
        if matches > 0 {
            redacted = redacted.replace(clean, token);
            replacements += matches;
        }
    }
    (redacted, replacements)
}
