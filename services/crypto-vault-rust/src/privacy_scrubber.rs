//! Zero-PII & K-Anonymity (k >= 5) scrubbing for OAG LCMS / OAG Dashboard exports (R05) and
//! Cap 79 whistleblower redaction (R28).
//!
//! Outbound analytics are built by CONSTRUCTION from authoritative reference data, not by
//! trying to recognise PII in caller-supplied text (M-09, M-12):
//! * scalar KPIs: only keys in the target's schema (the `mv_quarterly_acc_scorecard` columns)
//!   are published, and each value must match its exact numeric grammar;
//! * county cells: label and region come from the statutory 47-county table keyed by
//!   `county_code`; caller-supplied `county_name` / `office_region_id` are never echoed;
//! * SOPPEC cells: only the 13 statutory codes are accepted (M-05);
//! * every table gets primary + complementary suppression so no suppressed cell can be
//!   recovered by subtraction, plus a k-safe composite bucket;
//! * the final JSON is re-validated against the schema before it is released.

use regex::{Captures, Regex, RegexBuilder};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::sync::LazyLock;

// ---------------------------------------------------------------------------------------------
// Reference data (mirrors db/reference/003_kenya_baseline.sql and AGENTS.md R02 / R43)
// ---------------------------------------------------------------------------------------------

pub const KENYA_COUNTIES: [(i32, &str, &str); 47] = [
    (1, "Mombasa", "MOMBASA_REG"), (2, "Kwale", "MOMBASA_REG"), (3, "Kilifi", "MOMBASA_REG"),
    (4, "Tana River", "MOMBASA_REG"), (5, "Lamu", "MOMBASA_REG"), (6, "Taita-Taveta", "MOMBASA_REG"),
    (7, "Garissa", "GARISSA_REG"), (8, "Wajir", "GARISSA_REG"), (9, "Mandera", "GARISSA_REG"),
    (10, "Marsabit", "MERU_REG"), (11, "Isiolo", "MERU_REG"), (12, "Meru", "MERU_REG"),
    (13, "Tharaka-Nithi", "MERU_REG"), (14, "Embu", "MERU_REG"), (15, "Kitui", "NAIROBI_HQ"),
    (16, "Machakos", "NAIROBI_HQ"), (17, "Makueni", "NAIROBI_HQ"), (18, "Nyandarua", "NYERI_REG"),
    (19, "Nyeri", "NYERI_REG"), (20, "Kirinyaga", "NYERI_REG"), (21, "Murang'a", "NYERI_REG"),
    (22, "Kiambu", "NAIROBI_HQ"), (23, "Turkana", "ELDORET_REG"), (24, "West Pokot", "ELDORET_REG"),
    (25, "Samburu", "MERU_REG"), (26, "Trans-Nzoia", "ELDORET_REG"), (27, "Uasin Gishu", "ELDORET_REG"),
    (28, "Elgeyo-Marakwet", "ELDORET_REG"), (29, "Nandi", "ELDORET_REG"), (30, "Baringo", "NAKURU_REG"),
    (31, "Laikipia", "NAKURU_REG"), (32, "Nakuru", "NAKURU_REG"), (33, "Narok", "NAKURU_REG"),
    (34, "Kajiado", "NAIROBI_HQ"), (35, "Kericho", "NAKURU_REG"), (36, "Bomet", "NAKURU_REG"),
    (37, "Kakamega", "ELDORET_REG"), (38, "Vihiga", "ELDORET_REG"), (39, "Bungoma", "ELDORET_REG"),
    (40, "Busia", "ELDORET_REG"), (41, "Siaya", "KISUMU_REG"), (42, "Kisumu", "KISUMU_REG"),
    (43, "Homa Bay", "KISUMU_REG"), (44, "Migori", "KISUMU_REG"), (45, "Kisii", "KISUMU_REG"),
    (46, "Nyamira", "KISUMU_REG"), (47, "Nairobi City", "NAIROBI_HQ"),
];

pub const SOPPEC_CODES: [&str; 13] = [
    "WITHHOLDING_FUNDS", "FAILURE_TO_ACCOUNT", "FAILURE_RENDER_SERVICES", "FAILURE_INFORM_CLIENTS",
    "LACK_OF_INTEGRITY", "OVERCHARGING", "WITHOUT_INSTRUCTIONS", "WITHHOLDING_DOCUMENTS",
    "BREACH_UNDERTAKING", "NO_PRACTISING_CERT", "DISHONOURED_CHEQUE", "NO_ACC_RESPONSE",
    "CONFLICT_OF_INTEREST",
];

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Target {
    /// Court / Tribunal statistics only.
    Lcms,
    /// Aggregate KPIs + k-anonymous county heatmap + SOPPEC breakdown.
    Dashboard,
}

#[derive(Clone, Copy)]
enum Kind {
    Count,
    Kes,
    Score,
}

/// (key, kind, published to LCMS?) — keys are `mv_quarterly_acc_scorecard` column names.
const KPI_SCHEMA: [(&str, Kind, bool); 24] = [
    ("active_running_files", Kind::Count, false),
    ("total_registered_complaints", Kind::Count, false),
    ("total_help_forms_received", Kind::Count, false),
    ("walkin_counter_logs", Kind::Count, false),
    ("ihadr_referred_count", Kind::Count, false),
    ("ihadr_settled_count", Kind::Count, false),
    ("ihadr_escalated_count", Kind::Count, false),
    ("cogs_requests_received", Kind::Count, false),
    ("cogs_approved_count", Kind::Count, false),
    ("cogs_denied_count", Kind::Count, false),
    ("total_recovered_kes", Kind::Kes, false),
    ("ifmis_reconciled_revenue_kes", Kind::Kes, false),
    ("dt_filings_count", Kind::Count, true),
    ("dt_total_dispositions", Kind::Count, true),
    ("dt_disposed_settled", Kind::Count, true),
    ("dt_disposed_convicted", Kind::Count, true),
    ("dt_disposed_withdrawn", Kind::Count, true),
    ("dt_disposed_abated", Kind::Count, true),
    ("dt_disposed_acquitted", Kind::Count, true),
    ("active_suspensions_count", Kind::Count, true),
    ("active_strikeoffs_count", Kind::Count, true),
    ("outreach_events_count", Kind::Count, false),
    ("outreach_students_reached", Kind::Count, false),
    ("avg_citizen_csat_score", Kind::Score, false),
];

static COUNT_RE: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^(0|[1-9]\d{0,14})$").expect("count regex"));
static KES_RE: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^(0|[1-9]\d{0,14})\.\d{2}$").expect("kes regex"));
static SCORE_RE: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^\d{1,3}(\.\d{1,2})?$").expect("score regex"));

fn kind_matches(kind: Kind, v: &str) -> bool {
    match kind {
        Kind::Count => COUNT_RE.is_match(v),
        Kind::Kes => KES_RE.is_match(v),
        Kind::Score => SCORE_RE.is_match(v),
    }
}

// ---------------------------------------------------------------------------------------------
// PII detector (defense in depth on the final payload) — M-27
// ---------------------------------------------------------------------------------------------

static KENYAN_PII_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(concat!(
        // MSISDN: +254 / 254 / 0, then 7xx or 1xx and 6 more digits, separators allowed.
        r"(?P<phone>(?:\+254|\b254|\b0)[\s.-]?[71]\d{2}(?:[\s.-]?\d){6}\b)",
        r"|(?P<kra>\b[AP]\d{9}[A-Z]\b)",
        r"|(?P<p105>\bP\.105/\d{4,6}/\d{2}\b)",
        r"|(?P<accref>\b(?:MASTER-)?ACC(?:-LEG)?[/-]\d{4}[/-]\d{3,5}\b)",
        r"|(?P<inf>\bINF-\d{4}-\d{3}\b)",
        r"|(?P<nid>\b\d{7,8}\b)",
    ))
    .expect("valid combined Kenyan PII regex")
});

/// Strips Kenyan MSISDNs (with or without separators), KRA PINs, P.105 roll numbers, ACC
/// references, INF tokens and National IDs in a single regex pass.
pub fn redact_kenyan_pii(text: &str) -> (String, i32) {
    let mut count = 0i32;
    let out = KENYAN_PII_RE.replace_all(text, |caps: &Captures| {
        count += 1;
        if caps.name("phone").is_some() {
            "[REDACTED_PHONE]"
        } else if caps.name("kra").is_some() {
            "[REDACTED_KRA_PIN]"
        } else if caps.name("p105").is_some() {
            "[REDACTED_ROLL_NO]"
        } else if caps.name("accref").is_some() || caps.name("inf").is_some() {
            "[REDACTED_REF]"
        } else {
            "[REDACTED_ID]"
        }
    });
    (out.into_owned(), count)
}

// ---------------------------------------------------------------------------------------------
// K-anonymity suppression
// ---------------------------------------------------------------------------------------------

/// Primary + complementary suppression for one additive table.
///
/// * primary: every cell with `0 < count < k`;
/// * complementary: while exactly one cell is suppressed, or the suppressed cells sum to < k,
///   also suppress the smallest remaining positive cell. Afterwards the published total minus
///   the visible cells only reveals an aggregate of >= 2 cells holding >= k records.
pub fn suppression_mask(counts: &[i64], k: i64) -> Vec<bool> {
    let mut mask: Vec<bool> = counts.iter().map(|c| *c > 0 && *c < k).collect();
    if !mask.iter().any(|m| *m) {
        return mask;
    }
    loop {
        let n = mask.iter().filter(|m| **m).count();
        let sum: i64 = counts.iter().zip(&mask).filter(|(_, m)| **m).map(|(c, _)| *c).sum();
        if n >= 2 && sum >= k {
            break;
        }
        let next = counts
            .iter()
            .enumerate()
            .filter(|(i, c)| !mask[*i] && **c > 0)
            .min_by_key(|(_, c)| **c)
            .map(|(i, _)| i);
        match next {
            Some(i) => mask[i] = true,
            None => break, // everything positive is already suppressed
        }
    }
    mask
}

// ---------------------------------------------------------------------------------------------
// Request model & scrubbing
// ---------------------------------------------------------------------------------------------

pub struct CountyCellIn {
    pub county_code: i32,
    pub complaint_count: i64,
    pub total_recovered_kes: String,
}

pub struct SoppecCellIn {
    pub soppec_code: String,
    pub allegation_count: i64,
    pub total_claimed_kes: String,
}

pub struct ScrubInput {
    pub target: Target,
    pub k: i64,
    pub snapshot_timestamp_utc: String,
    pub scalar_kpis: BTreeMap<String, String>,
    pub county_cells: Vec<CountyCellIn>,
    pub soppec_cells: Vec<SoppecCellIn>,
    /// Number of caller-supplied free-text labels discarded in favour of authoritative ones.
    pub discarded_labels: i32,
}

#[derive(Debug)]
pub struct ScrubOutput {
    pub payload: Value,
    pub suppressed_cells: i32,
    pub withheld_fields: i32,
}

#[derive(Debug, thiserror::Error, PartialEq)]
pub enum ScrubError {
    #[error("ERR_INVALID_KPI_VALUE: {0}")]
    InvalidKpi(String),
    #[error("ERR_UNKNOWN_COUNTY_CODE: {0}")]
    UnknownCounty(i32),
    #[error("ERR_DUPLICATE_CELL: {0}")]
    Duplicate(String),
    #[error("ERR_UNKNOWN_SOPPEC_CODE")]
    UnknownSoppec,
    #[error("ERR_NEGATIVE_COUNT")]
    NegativeCount,
    #[error("ERR_INVALID_DECIMAL_AMOUNT")]
    InvalidAmount,
    #[error("ERR_PAYLOAD_SCHEMA_VIOLATION: {0}")]
    Schema(String),
}

fn kes_sum(values: &[&str]) -> Result<String, ScrubError> {
    let mut total = rust_decimal::Decimal::ZERO;
    for v in values {
        let d: rust_decimal::Decimal = v.parse().map_err(|_| ScrubError::InvalidAmount)?;
        total = total.checked_add(d).ok_or(ScrubError::InvalidAmount)?;
    }
    Ok(total.round_dp(2).to_string())
}

fn normalize_kes(v: &str) -> Result<String, ScrubError> {
    let v = if v.trim().is_empty() { "0.00" } else { v.trim() };
    let d: rust_decimal::Decimal = v.parse().map_err(|_| ScrubError::InvalidAmount)?;
    if d.is_sign_negative() || d.scale() > 2 {
        return Err(ScrubError::InvalidAmount);
    }
    let mut d = d;
    d.rescale(2);
    let s = d.to_string();
    if KES_RE.is_match(&s) { Ok(s) } else { Err(ScrubError::InvalidAmount) }
}

pub fn scrub(input: ScrubInput) -> Result<ScrubOutput, ScrubError> {
    let k = input.k.max(5);
    let mut withheld = input.discarded_labels;

    // Scalars: schema allowlist + exact numeric grammar.
    let mut scalars = BTreeMap::new();
    for (key, value) in &input.scalar_kpis {
        match KPI_SCHEMA.iter().find(|(name, _, _)| name == key) {
            Some((_, kind, lcms)) if input.target == Target::Dashboard || *lcms => {
                let v = value.trim();
                if !kind_matches(*kind, v) {
                    return Err(ScrubError::InvalidKpi(key.clone()));
                }
                scalars.insert(key.clone(), Value::String(v.to_string()));
            }
            _ => withheld += 1, // unknown key or not permitted for this target: never published
        }
    }

    let mut suppressed_total = 0i32;
    let mut payload = json!({
        "schema": "accmis.analytics.v1",
        "target": if input.target == Target::Lcms { "OAG_LCMS" } else { "OAG_DASHBOARD" },
        "k_anonymity_threshold": k,
        "snapshot_timestamp_utc": input.snapshot_timestamp_utc,
        "scalar_kpis": scalars,
    });

    if input.target == Target::Dashboard {
        // County heatmap from authoritative labels.
        let mut seen = BTreeSet::new();
        let mut rows = Vec::with_capacity(input.county_cells.len());
        for c in &input.county_cells {
            let (code, name, region) = KENYA_COUNTIES
                .iter()
                .find(|(code, _, _)| *code == c.county_code)
                .copied()
                .ok_or(ScrubError::UnknownCounty(c.county_code))?;
            if !seen.insert(code) {
                return Err(ScrubError::Duplicate(format!("county {code}")));
            }
            if c.complaint_count < 0 {
                return Err(ScrubError::NegativeCount);
            }
            rows.push((code, name, region, c.complaint_count, normalize_kes(&c.total_recovered_kes)?));
        }
        let mask = suppression_mask(&rows.iter().map(|r| r.3).collect::<Vec<_>>(), k);
        let (cells, composite, n) = build_cells(&rows, &mask, k, |(code, name, region, count, kes), hide| {
            json!({
                "county_code": code, "county_name": name, "office_region_id": region,
                "complaint_count": if hide { Value::Null } else { json!(count) },
                "total_recovered_kes": if hide { Value::Null } else { json!(kes) },
                "suppressed": hide,
            })
        })?;
        suppressed_total += n;
        payload["county_cells"] = Value::Array(cells);
        payload["county_suppressed_composite"] = composite;

        // SOPPEC violation categories (M-05).
        let mut seen = BTreeSet::new();
        let mut rows = Vec::with_capacity(input.soppec_cells.len());
        for s in &input.soppec_cells {
            let code = SOPPEC_CODES
                .iter()
                .find(|c| **c == s.soppec_code.trim())
                .copied()
                .ok_or(ScrubError::UnknownSoppec)?;
            if !seen.insert(code) {
                return Err(ScrubError::Duplicate(code.to_string()));
            }
            if s.allegation_count < 0 {
                return Err(ScrubError::NegativeCount);
            }
            rows.push((code, s.allegation_count, normalize_kes(&s.total_claimed_kes)?));
        }
        let mask = suppression_mask(&rows.iter().map(|r| r.1).collect::<Vec<_>>(), k);
        let (cells, composite, n) = build_cells(&rows, &mask, k, |(code, count, kes), hide| {
            json!({
                "soppec_code": code,
                "allegation_count": if hide { Value::Null } else { json!(count) },
                "total_claimed_kes": if hide { Value::Null } else { json!(kes) },
                "suppressed": hide,
            })
        })?;
        suppressed_total += n;
        payload["soppec_cells"] = Value::Array(cells);
        payload["soppec_suppressed_composite"] = composite;
    } else {
        // LCMS receives court statistics only.
        withheld += i32::try_from(input.county_cells.len() + input.soppec_cells.len()).unwrap_or(i32::MAX);
    }

    verify_payload(&payload, input.target)?;
    Ok(ScrubOutput { payload, suppressed_cells: suppressed_total, withheld_fields: withheld })
}

trait CellCounts {
    fn count(&self) -> i64;
    fn kes(&self) -> &str;
}
impl CellCounts for (i32, &str, &str, i64, String) {
    fn count(&self) -> i64 {
        self.3
    }
    fn kes(&self) -> &str {
        &self.4
    }
}
impl CellCounts for (&str, i64, String) {
    fn count(&self) -> i64 {
        self.1
    }
    fn kes(&self) -> &str {
        &self.2
    }
}

/// Renders cells and a composite bucket of the suppressed ones. The composite is itself
/// suppressed (null) unless it aggregates >= 2 cells and >= k records.
fn build_cells<R: CellCounts + Clone>(
    rows: &[R],
    mask: &[bool],
    k: i64,
    render: impl Fn(R, bool) -> Value,
) -> Result<(Vec<Value>, Value, i32), ScrubError> {
    let cells = rows.iter().cloned().zip(mask).map(|(r, hide)| render(r, *hide)).collect();
    let hidden: Vec<&R> = rows.iter().zip(mask).filter(|(_, m)| **m).map(|(r, _)| r).collect();
    let n = i32::try_from(hidden.len()).unwrap_or(i32::MAX);
    let count: i64 = hidden.iter().map(|r| r.count()).sum();
    let composite = if hidden.len() >= 2 && count >= k {
        json!({
            "cells": n,
            "count": count,
            "total_kes": kes_sum(&hidden.iter().map(|r| r.kes()).collect::<Vec<_>>())?,
        })
    } else {
        Value::Null
    };
    Ok((cells, composite, n))
}

/// Final gate: the serialized payload may only contain schema-approved keys and values.
fn verify_payload(payload: &Value, target: Target) -> Result<(), ScrubError> {
    let bad = |m: &str| Err(ScrubError::Schema(m.to_string()));
    let Some(top) = payload.as_object() else { return bad("not an object") };
    let allowed_top: &[&str] = match target {
        Target::Lcms => &["schema", "target", "k_anonymity_threshold", "snapshot_timestamp_utc", "scalar_kpis"],
        Target::Dashboard => &[
            "schema", "target", "k_anonymity_threshold", "snapshot_timestamp_utc", "scalar_kpis",
            "county_cells", "county_suppressed_composite", "soppec_cells", "soppec_suppressed_composite",
        ],
    };
    if let Some(k) = top.keys().find(|k| !allowed_top.contains(&k.as_str())) {
        return bad(&format!("unexpected key {k}"));
    }
    for (key, v) in top.get("scalar_kpis").and_then(Value::as_object).into_iter().flatten() {
        let ok = KPI_SCHEMA
            .iter()
            .any(|(n, kind, lcms)| n == key && (target == Target::Dashboard || *lcms) && v.as_str().is_some_and(|s| kind_matches(*kind, s)));
        if !ok {
            return bad(&format!("scalar {key}"));
        }
    }
    for cell in top.get("county_cells").and_then(Value::as_array).into_iter().flatten() {
        let code = cell["county_code"].as_i64().unwrap_or(-1);
        let ok = KENYA_COUNTIES.iter().any(|(c, n, r)| {
            i64::from(*c) == code && cell["county_name"] == *n && cell["office_region_id"] == *r
        });
        if !ok {
            return bad("county label not authoritative");
        }
    }
    for cell in top.get("soppec_cells").and_then(Value::as_array).into_iter().flatten() {
        if !cell["soppec_code"].as_str().is_some_and(|c| SOPPEC_CODES.contains(&c)) {
            return bad("soppec code");
        }
    }
    // Defense in depth: no PII pattern may appear in any free-text string of the payload.
    let ts = top.get("snapshot_timestamp_utc").and_then(Value::as_str).unwrap_or_default();
    if redact_kenyan_pii(ts).1 != 0 {
        return bad("timestamp carries identifier-like content");
    }
    Ok(())
}

// ---------------------------------------------------------------------------------------------
// Cap 79 whistleblower redaction (M-06, M-26)
// ---------------------------------------------------------------------------------------------

pub const MAX_SENSITIVE_TERMS: usize = 512;
pub const MAX_TERM_CHARS: usize = 256;
pub const MAX_REDACTION_TEXT_BYTES: usize = 4 * 1024 * 1024;

#[derive(Debug, thiserror::Error, PartialEq)]
pub enum RedactError {
    #[error("ERR_REDACTION_LIMIT: {0}")]
    Limit(&'static str),
    #[error("ERR_REDACTION_PATTERN: {0}")]
    Pattern(String),
}

/// Masks informant terms behind the sealed `INF-YYYY-XXX` token.
///
/// * matching is Unicode case-insensitive and tolerant of any run of whitespace between the
///   words of a term (`JANE  WANJIKU`, `Jane\nWanjiku`);
/// * all terms are compiled into ONE alternation and replaced in a SINGLE left-to-right pass
///   over the ORIGINAL text, so inserted tokens are never re-scanned (no amplification, no
///   corruption of the token, exact replacement count);
/// * overlaps resolve as leftmost-then-longest (terms are tried longest first).
pub fn redact_whistleblower_terms(
    token: &str,
    raw_text: &str,
    sensitive_terms: &[String],
) -> Result<(String, i32), RedactError> {
    if raw_text.len() > MAX_REDACTION_TEXT_BYTES {
        return Err(RedactError::Limit("raw_text exceeds 4 MiB"));
    }
    if sensitive_terms.len() > MAX_SENSITIVE_TERMS {
        return Err(RedactError::Limit("more than 512 sensitive terms"));
    }
    let mut patterns: Vec<(usize, String)> = Vec::new();
    for term in sensitive_terms {
        let words: Vec<&str> = term.split_whitespace().collect();
        if words.is_empty() {
            continue;
        }
        if term.chars().count() > MAX_TERM_CHARS {
            return Err(RedactError::Limit("sensitive term exceeds 256 characters"));
        }
        let pat = words.iter().map(|w| regex::escape(w)).collect::<Vec<_>>().join(r"\s+");
        patterns.push((words.iter().map(|w| w.chars().count()).sum(), pat));
    }
    if patterns.is_empty() {
        return Ok((raw_text.to_string(), 0));
    }
    patterns.sort_by(|a, b| b.0.cmp(&a.0).then_with(|| a.1.cmp(&b.1)));
    patterns.dedup_by(|a, b| a.1 == b.1);
    let alternation = patterns.iter().map(|(_, p)| format!("(?:{p})")).collect::<Vec<_>>().join("|");
    let re = RegexBuilder::new(&alternation)
        .case_insensitive(true)
        .unicode(true)
        .size_limit(16 * 1024 * 1024)
        .build()
        .map_err(|e| RedactError::Pattern(e.to_string()))?;

    let mut count = 0i32;
    let out = re.replace_all(raw_text, |_: &Captures| {
        count = count.saturating_add(1);
        token
    });
    Ok((out.into_owned(), count))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dashboard(scalars: &[(&str, &str)], counties: &[(i32, i64)], soppec: &[(&str, i64)]) -> ScrubInput {
        ScrubInput {
            target: Target::Dashboard,
            k: 5,
            snapshot_timestamp_utc: "2026-12-04T00:00:00Z".into(),
            scalar_kpis: scalars.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect(),
            county_cells: counties
                .iter()
                .map(|(c, n)| CountyCellIn { county_code: *c, complaint_count: *n, total_recovered_kes: "1000.00".into() })
                .collect(),
            soppec_cells: soppec
                .iter()
                .map(|(c, n)| SoppecCellIn { soppec_code: c.to_string(), allegation_count: *n, total_claimed_kes: "10.50".into() })
                .collect(),
            discarded_labels: 0,
        }
    }

    #[test]
    fn complementary_suppression_hides_small_cells_and_their_sum() {
        // Lamu (2) primary; smallest neighbour (Tana River 6) complementary; Nairobi visible.
        assert_eq!(suppression_mask(&[2, 6, 142], 5), vec![true, true, false]);
        // Two primaries summing to < k need a third cell.
        assert_eq!(suppression_mask(&[1, 1, 9, 50], 5), vec![true, true, true, false]);
        // Nothing small: nothing hidden. Zeros are published.
        assert_eq!(suppression_mask(&[0, 5, 9], 5), vec![false, false, false]);
    }

    #[test]
    fn soppec_cells_are_scrubbed_and_returned() {
        let out = scrub(dashboard(&[], &[], &[("WITHHOLDING_FUNDS", 8), ("OVERCHARGING", 2), ("LACK_OF_INTEGRITY", 30)]))
            .expect("scrub");
        let cells = out.payload["soppec_cells"].as_array().expect("cells");
        assert_eq!(cells.len(), 3, "every category is returned, not dropped from the response");
        assert!(cells[1]["allegation_count"].is_null(), "count 2 < k is primary-suppressed");
        assert!(cells[0]["allegation_count"].is_null(), "smallest peer (8) is complementary-suppressed");
        assert_eq!(cells[2]["allegation_count"], 30, "eligible aggregate is preserved");
        assert_eq!(out.suppressed_cells, 2);
        assert_eq!(out.payload["soppec_suppressed_composite"]["count"], 10, "k-safe composite bucket");
    }

    #[test]
    fn numeric_kpis_survive_and_unknown_keys_are_withheld() {
        let out = scrub(dashboard(
            &[("total_registered_complaints", "12345678"), ("total_recovered_kes", "24794270.00"), ("complainant_phone", "0712345678")],
            &[],
            &[],
        ))
        .expect("scrub");
        assert_eq!(out.payload["scalar_kpis"]["total_registered_complaints"], "12345678");
        assert_eq!(out.payload["scalar_kpis"]["total_recovered_kes"], "24794270.00");
        assert!(out.payload["scalar_kpis"].get("complainant_phone").is_none());
        assert_eq!(out.withheld_fields, 1);
        assert!(matches!(
            scrub(dashboard(&[("total_recovered_kes", "1e9")], &[], &[])),
            Err(ScrubError::InvalidKpi(_))
        ));
    }

    #[test]
    fn county_labels_come_from_reference_data() {
        let out = scrub(dashboard(&[], &[(47, 142), (5, 9)], &[])).expect("scrub");
        let text = out.payload.to_string();
        assert!(text.contains("Nairobi City") && text.contains("Lamu"));
        assert!(matches!(scrub(dashboard(&[], &[(99, 10)], &[])), Err(ScrubError::UnknownCounty(99))));
    }

    #[test]
    fn lcms_gets_court_statistics_only() {
        let mut input = dashboard(&[("dt_filings_count", "47"), ("total_recovered_kes", "1.00")], &[(47, 100)], &[]);
        input.target = Target::Lcms;
        let out = scrub(input).expect("scrub");
        assert_eq!(out.payload["scalar_kpis"]["dt_filings_count"], "47");
        assert!(out.payload["scalar_kpis"].get("total_recovered_kes").is_none());
        assert!(out.payload.get("county_cells").is_none());
    }

    #[test]
    fn pii_detector_handles_separated_phones_and_identifiers() {
        for raw in ["Contact 0712 345 678", "+254 712 345 678", "0712-345-678", "0712345678"] {
            let (clean, n) = redact_kenyan_pii(raw);
            assert_eq!(n, 1, "{raw}");
            assert!(clean.contains("[REDACTED_PHONE]"), "{raw} -> {clean}");
        }
        let (clean, n) = redact_kenyan_pii("ID 29845120 KRA A001234567Z roll P.105/14820/19 file ACC/2026/00417");
        assert_eq!(n, 4);
        assert!(!clean.contains("29845120") && !clean.contains("P.105") && !clean.contains("ACC/2026"));
    }

    #[test]
    fn whistleblower_redaction_is_case_insensitive_single_pass() {
        let (out, n) = redact_whistleblower_terms(
            "INF-2026-042",
            "JANE WANJIKU met jane  wanjiku and Jane\nWanjiku.",
            &["Jane Wanjiku".to_string()],
        )
        .expect("redact");
        assert_eq!(n, 3);
        assert_eq!(out, "INF-2026-042 met INF-2026-042 and INF-2026-042.");
    }

    #[test]
    fn inserted_tokens_are_never_rescanned() {
        // Previously: 30 "-" terms doubled the text each pass (~11 GiB). Now: one linear pass.
        let terms = vec!["-".to_string(); 30];
        let (out, n) = redact_whistleblower_terms("INF-2026-001", "a-b", &terms).expect("redact");
        assert_eq!(out, "aINF-2026-001b");
        assert_eq!(n, 1);
        let (out, n) = redact_whistleblower_terms("INF-2026-001", "Ann Annabel", &["Ann".into(), "Annabel".into()]).expect("r");
        assert_eq!((out.as_str(), n), ("INF-2026-001 INF-2026-001", 2), "longest match wins at a position");
    }
}
