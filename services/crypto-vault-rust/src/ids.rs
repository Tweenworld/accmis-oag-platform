//! Canonical identifier validation (AGENTS.md §9.5). Identifiers become WORM object keys and
//! PDF text, so anything outside these grammars is rejected before use (path traversal, key
//! collisions, PDF content injection).

use regex::Regex;
use std::sync::LazyLock;
use tonic::Status;

macro_rules! re {
    ($name:ident, $pat:expr) => {
        static $name: LazyLock<Regex> = LazyLock::new(|| Regex::new($pat).expect("static identifier regex"));
    };
}

re!(OPAQUE_ID, r"^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$");
re!(CASE_REF, r"^[A-Za-z0-9][A-Za-z0-9/._-]{0,63}$");
re!(COGS_SERIAL, r"^COGS-(?:\d{4}-\d{5}|DEMO-[A-Z0-9-]+)$");
re!(P105, r"^P\.105/\d{4,6}/\d{2}$");
re!(INF_TOKEN, r"^INF-\d{4}-\d{3}$");
re!(BATES_PREFIX, r"^[A-Z0-9][A-Z0-9-]{0,31}$");
re!(SHA256_HEX, r"^[0-9a-f]{64}$");

fn check(re: &Regex, value: &str, field: &str) -> Result<(), Status> {
    if re.is_match(value) && !value.contains("..") {
        Ok(())
    } else {
        Err(Status::invalid_argument(format!("ERR_INVALID_IDENTIFIER: {field}")))
    }
}

pub fn opaque_id(v: &str, field: &str) -> Result<(), Status> {
    check(&OPAQUE_ID, v, field)
}
pub fn case_ref(v: &str, field: &str) -> Result<(), Status> {
    check(&CASE_REF, v, field)
}
pub fn cogs_serial(v: &str) -> Result<(), Status> {
    check(&COGS_SERIAL, v, "certificate_serial")
}
pub fn p105(v: &str) -> Result<(), Status> {
    check(&P105, v, "p105_roll_number")
}
pub fn inf_token(v: &str) -> Result<(), Status> {
    check(&INF_TOKEN, v, "whistleblower_token")
}
pub fn bates_prefix(v: &str) -> Result<(), Status> {
    check(&BATES_PREFIX, v, "bates_prefix")
}
pub fn sha256_hex(v: &str, field: &str) -> Result<(), Status> {
    check(&SHA256_HEX, v, field)
}

/// RFC 3339 UTC with a literal `Z` suffix (vault.proto CONVENTIONS) — signed inputs must use
/// exactly this form so both sides hash identical bytes.
pub fn utc_timestamp(v: &str, field: &str) -> Result<chrono::DateTime<chrono::Utc>, Status> {
    if !v.ends_with('Z') {
        return Err(Status::invalid_argument(format!("ERR_INVALID_TIMESTAMP: {field} must end in Z")));
    }
    chrono::DateTime::parse_from_rfc3339(v)
        .map(|d| d.with_timezone(&chrono::Utc))
        .map_err(|_| Status::invalid_argument(format!("ERR_INVALID_TIMESTAMP: {field}")))
}

/// Makes a case reference safe as a single WORM key segment.
pub fn key_segment(v: &str) -> String {
    v.replace('/', "_")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_traversal_and_accepts_canonical_forms() {
        assert!(opaque_id("../../etc", "x").is_err());
        assert!(opaque_id("a..b", "x").is_err());
        assert!(opaque_id("0193e6d2-7c1a-7b4e-9a51-1f2e3d4c5b6a", "x").is_ok());
        assert!(case_ref("ACC/2026/00417", "x").is_ok());
        assert!(cogs_serial("COGS-2026-00097").is_ok());
        assert!(cogs_serial("COGS-DEMO-VALID-001").is_ok());
        assert!(cogs_serial("COGS-DEMO-UNSIGNED-001").is_ok());
        assert!(cogs_serial("COGS-2026-1234").is_err());
        assert!(cogs_serial("COGS-DEMO-").is_err());
        assert!(cogs_serial("COGS-DEMO-bad").is_err());
        assert!(cogs_serial("COGS-OTHER-001").is_err());
        assert!(p105("P.105/14820/19").is_ok());
        assert!(inf_token("INF-2026-042").is_ok());
        assert!(bates_prefix("OAG-ACC-SUBP-2026").is_ok());
        assert!(bates_prefix("x) Tj (evil").is_err());
        assert!(utc_timestamp("2026-12-01T09:15:00Z", "t").is_ok());
        assert!(utc_timestamp("2026-12-01T12:15:00+03:00", "t").is_err());
    }
}
