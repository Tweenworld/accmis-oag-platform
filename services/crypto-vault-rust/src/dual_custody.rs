//! Independent dual-custody verification for subpoena exports (R30/R34; M-07).
//!
//! The vault no longer trusts two request-body strings. It verifies, itself, against the
//! Keycloak realm JWKS:
//! 1. the REQUESTER's access token (`requester_access_token`): RS256, issuer, audience,
//!    expiry, `typ=Bearer`, and `sub == requester_sub`;
//! 2. the APPROVER's step-up approval token (`dual_custody_approval_token`, the same JWT core-go
//!    receives as `X-Subpoena-Approval`): RS256, issuer, audience, expiry, `acr` equal to the
//!    configured step-up level, `sub == break_glass_approver_sub != requester_sub`, and a
//!    `subpoena_export_approval` grant whose subpoena reference, requester and complaint set
//!    exactly match this request;
//! 3. single use: the approval `jti` is burned in WORM with a create-only write, so a captured
//!    approval cannot be replayed against any vault replica.
//!
//! A compromised core-go therefore cannot mint an export on its own: it would need a
//! Keycloak-signed approval issued to a different human for exactly this scope.

use crate::config::OidcConfig;
use base64::{engine::general_purpose::URL_SAFE_NO_PAD as B64URL, Engine as _};
use serde_json::Value;
use std::collections::{BTreeSet, HashMap};
use std::sync::RwLock;
use std::time::{Duration, Instant};

const CLOCK_SKEW_SECS: i64 = 30;
const JWKS_MIN_REFRESH: Duration = Duration::from_secs(30);
const MAX_TOKEN_BYTES: usize = 16 * 1024;

#[derive(Debug, thiserror::Error)]
pub enum CustodyError {
    #[error("ERR_DUAL_CUSTODY_REQUIRED: {0}")]
    Denied(String),
    #[error("ERR_STEP_UP_MFA_REQUIRED: approval token acr {0:?} is not the required step-up level")]
    StepUp(String),
    #[error("ERR_IDENTITY_PROVIDER_UNAVAILABLE: {0}")]
    Unavailable(String),
}

impl From<CustodyError> for tonic::Status {
    fn from(e: CustodyError) -> Self {
        match e {
            CustodyError::Unavailable(_) => tonic::Status::unavailable(e.to_string()),
            _ => tonic::Status::permission_denied(e.to_string()),
        }
    }
}

struct Jwks {
    fetched_at: Option<Instant>,
    keys: HashMap<String, (Vec<u8>, Vec<u8>)>, // kid -> (n, e)
}

pub struct OidcVerifier {
    cfg: OidcConfig,
    http: reqwest::Client,
    jwks: RwLock<Jwks>,
}

pub struct VerifiedApproval {
    pub approver_sub: String,
    pub jti: String,
    /// When the grant pins `evidence_ids`, exactly these exhibits may be exported. Otherwise
    /// every exhibit's sealed complaint reference must be one of the approved complaints.
    pub approved_evidence_ids: Option<BTreeSet<String>>,
}

fn deny(msg: impl Into<String>) -> CustodyError {
    CustodyError::Denied(msg.into())
}

impl OidcVerifier {
    pub fn new(cfg: OidcConfig, http: reqwest::Client) -> Self {
        Self { cfg, http, jwks: RwLock::new(Jwks { fetched_at: None, keys: HashMap::new() }) }
    }

    pub fn required_acr(&self) -> &str {
        &self.cfg.approval_acr
    }

    async fn refresh_jwks(&self) -> Result<(), CustodyError> {
        {
            let j = self.jwks.read().unwrap_or_else(|e| e.into_inner());
            if j.fetched_at.is_some_and(|t| t.elapsed() < JWKS_MIN_REFRESH) {
                return Ok(());
            }
        }
        let body: Value = self
            .http
            .get(&self.cfg.jwks_url)
            .timeout(Duration::from_secs(5))
            .send()
            .await
            .map_err(|e| CustodyError::Unavailable(format!("JWKS fetch: {e}")))?
            .json()
            .await
            .map_err(|e| CustodyError::Unavailable(format!("JWKS decode: {e}")))?;
        let mut keys = HashMap::new();
        for k in body["keys"].as_array().into_iter().flatten() {
            if k["kty"] != "RSA" || k.get("use").is_some_and(|u| u != "sig") {
                continue;
            }
            if let (Some(kid), Some(n), Some(e)) = (k["kid"].as_str(), k["n"].as_str(), k["e"].as_str())
                && let (Ok(n), Ok(e)) = (B64URL.decode(n), B64URL.decode(e))
            {
                keys.insert(kid.to_string(), (n, e));
            }
        }
        let mut j = self.jwks.write().unwrap_or_else(|e| e.into_inner());
        j.keys = keys;
        j.fetched_at = Some(Instant::now());
        Ok(())
    }

    fn key(&self, kid: &str) -> Option<(Vec<u8>, Vec<u8>)> {
        self.jwks.read().unwrap_or_else(|e| e.into_inner()).keys.get(kid).cloned()
    }

    /// Verifies a Keycloak RS256 access token and returns its claims.
    pub async fn verify(&self, token: &str, now_unix: i64) -> Result<Value, CustodyError> {
        if token.is_empty() || token.len() > MAX_TOKEN_BYTES {
            return Err(deny("token missing or oversized"));
        }
        let mut parts = token.split('.');
        let (Some(h), Some(p), Some(s), None) = (parts.next(), parts.next(), parts.next(), parts.next()) else {
            return Err(deny("token is not a compact JWS"));
        };
        let header: Value = serde_json::from_slice(&B64URL.decode(h).map_err(|_| deny("header encoding"))?)
            .map_err(|_| deny("header json"))?;
        if header["alg"] != "RS256" {
            return Err(deny("only RS256 is accepted"));
        }
        let kid = header["kid"].as_str().ok_or_else(|| deny("kid missing"))?;
        let sig = B64URL.decode(s).map_err(|_| deny("signature encoding"))?;

        let (n, e) = match self.key(kid) {
            Some(k) => k,
            None => {
                self.refresh_jwks().await?;
                self.key(kid).ok_or_else(|| deny("unknown signing key"))?
            }
        };
        let signing_input = &token[..h.len() + 1 + p.len()];
        ring::signature::RsaPublicKeyComponents { n: &n, e: &e }
            .verify(&ring::signature::RSA_PKCS1_2048_8192_SHA256, signing_input.as_bytes(), &sig)
            .map_err(|_| deny("signature invalid"))?;

        let claims: Value = serde_json::from_slice(&B64URL.decode(p).map_err(|_| deny("payload encoding"))?)
            .map_err(|_| deny("payload json"))?;
        validate_registered_claims(&claims, &self.cfg, now_unix)?;
        Ok(claims)
    }
}

pub fn validate_registered_claims(c: &Value, cfg: &OidcConfig, now: i64) -> Result<(), CustodyError> {
    if c["iss"] != cfg.issuer.as_str() {
        return Err(deny("issuer mismatch"));
    }
    let aud_ok = match &c["aud"] {
        Value::String(a) => a == &cfg.audience,
        Value::Array(a) => a.iter().any(|v| v == cfg.audience.as_str()),
        _ => false,
    };
    if !aud_ok {
        return Err(deny("audience mismatch"));
    }
    let exp = c["exp"].as_i64().ok_or_else(|| deny("exp missing"))?;
    if exp + CLOCK_SKEW_SECS < now {
        return Err(deny("token expired"));
    }
    if c["nbf"].as_i64().is_some_and(|nbf| nbf - CLOCK_SKEW_SECS > now) {
        return Err(deny("token not yet valid"));
    }
    if c["typ"] != "Bearer" {
        return Err(deny("not an access token"));
    }
    if c["sub"].as_str().is_none_or(|s| s.trim().is_empty()) {
        return Err(deny("sub missing"));
    }
    Ok(())
}

pub struct SubpoenaScope<'a> {
    pub subpoena_reference: &'a str,
    pub requester_sub: &'a str,
    pub approver_sub: &'a str,
    pub complaint_refs: &'a [String],
}

/// Pure policy check over already signature-verified claims (unit-testable).
pub fn check_scope(
    requester: &Value,
    approval: &Value,
    scope: &SubpoenaScope<'_>,
    required_acr: &str,
) -> Result<VerifiedApproval, CustodyError> {
    let req_sub = requester["sub"].as_str().unwrap_or_default();
    let app_sub = approval["sub"].as_str().unwrap_or_default();
    if req_sub != scope.requester_sub {
        return Err(deny("requester_sub is not the authenticated requester"));
    }
    if app_sub != scope.approver_sub {
        return Err(deny("break_glass_approver_sub is not the approval token subject"));
    }
    if req_sub == app_sub {
        return Err(deny("requester and approver must be different officers"));
    }
    let acr = approval["acr"].as_str().unwrap_or_default();
    if acr != required_acr {
        return Err(CustodyError::StepUp(acr.to_string()));
    }
    let grant = &approval["subpoena_export_approval"];
    if grant["subpoena_reference"] != scope.subpoena_reference {
        return Err(deny("approval is for a different subpoena"));
    }
    if grant["requester_sub"] != scope.requester_sub {
        return Err(deny("approval names a different requester"));
    }
    let approved: BTreeSet<&str> = grant["complaint_refs"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
    let requested: BTreeSet<&str> = scope.complaint_refs.iter().map(String::as_str).collect();
    if approved.is_empty() || approved != requested {
        return Err(deny("approval does not cover exactly the requested complaints"));
    }
    let jti = approval["jti"].as_str().filter(|j| !j.is_empty()).ok_or_else(|| deny("approval jti missing"))?;
    let approved_evidence_ids = grant["evidence_ids"]
        .as_array()
        .map(|ids| ids.iter().filter_map(Value::as_str).map(str::to_string).collect());
    Ok(VerifiedApproval { approver_sub: app_sub.to_string(), jti: jti.to_string(), approved_evidence_ids })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn cfg() -> OidcConfig {
        OidcConfig {
            issuer: "https://kc/realms/acc-staff".into(),
            jwks_url: "https://kc/certs".into(),
            audience: "accmis-core-go-api".into(),
            approval_acr: "mfa".into(),
        }
    }

    fn approval() -> Value {
        json!({
            "sub": "supervisor_mutua", "acr": "mfa", "jti": "j-1",
            "subpoena_export_approval": {
                "subpoena_reference": "EACC/INV/2026/089",
                "requester_sub": "counsel_kamau",
                "complaint_refs": ["ACC/2026/00417", "ACC/2026/00418"],
            }
        })
    }

    fn scope<'a>(refs: &'a [String]) -> SubpoenaScope<'a> {
        SubpoenaScope {
            subpoena_reference: "EACC/INV/2026/089",
            requester_sub: "counsel_kamau",
            approver_sub: "supervisor_mutua",
            complaint_refs: refs,
        }
    }

    #[test]
    fn accepts_matching_independent_approval() {
        let refs = vec!["ACC/2026/00418".to_string(), "ACC/2026/00417".to_string()];
        let ok = check_scope(&json!({"sub": "counsel_kamau"}), &approval(), &scope(&refs), "mfa").expect("ok");
        assert_eq!(ok.jti, "j-1");
    }

    #[test]
    fn rejects_forged_identity_scope_widening_and_missing_step_up() {
        let refs = vec!["ACC/2026/00417".to_string(), "ACC/2026/00418".to_string()];
        assert!(check_scope(&json!({"sub": "someone_else"}), &approval(), &scope(&refs), "mfa").is_err());
        let wider = vec!["ACC/2026/00417".to_string(), "ACC/2026/00418".to_string(), "ACC/2026/00999".to_string()];
        assert!(check_scope(&json!({"sub": "counsel_kamau"}), &approval(), &scope(&wider), "mfa").is_err());
        let mut weak = approval();
        weak["acr"] = json!("1");
        assert!(matches!(
            check_scope(&json!({"sub": "counsel_kamau"}), &weak, &scope(&refs), "mfa"),
            Err(CustodyError::StepUp(_))
        ));
        let mut same = approval();
        same["sub"] = json!("counsel_kamau");
        let mut s = scope(&refs);
        s.approver_sub = "counsel_kamau";
        assert!(check_scope(&json!({"sub": "counsel_kamau"}), &same, &s, "mfa").is_err());
    }

    #[test]
    fn registered_claims_are_enforced() {
        let c = cfg();
        let good = json!({"iss": c.issuer, "aud": ["x", c.audience], "exp": 2000, "typ": "Bearer", "sub": "a"});
        assert!(validate_registered_claims(&good, &c, 1000).is_ok());
        let mut expired = good.clone();
        expired["exp"] = json!(100);
        assert!(validate_registered_claims(&expired, &c, 1000).is_err());
        let mut wrong_iss = good.clone();
        wrong_iss["iss"] = json!("https://evil");
        assert!(validate_registered_claims(&wrong_iss, &c, 1000).is_err());
        let mut id_token = good;
        id_token["typ"] = json!("ID");
        assert!(validate_registered_claims(&id_token, &c, 1000).is_err());
    }
}
