//! Minimal RFC 3161 Time-Stamp Protocol client (M-08).
//!
//! Builds a DER `TimeStampReq` (SHA-256 imprint, random nonce, certReq=TRUE), POSTs it to the
//! configured sovereign TSA, and validates the `TimeStampResp`:
//! * PKIStatus is `granted` (0) or `grantedWithMods` (1);
//! * the token is CMS SignedData whose eContentType is id-ct-TSTInfo;
//! * TSTInfo.messageImprint equals the SHA-256 we asked to be stamped;
//! * TSTInfo.nonce equals our nonce (replay / response-mixup protection).
//!
//! The full DER `TimeStampToken` is returned verbatim so it can be stored with the seal and
//! re-verified offline (e.g. `openssl ts -verify`) against the TSA's certificate chain.
//! CMS signer-certificate path validation is intentionally left to that offline/archival
//! verifier, which holds the TSA trust anchors.

use rand::RngCore;
use std::time::Duration;

const SHA256_ALG_ID: [u8; 15] = [
    0x30, 0x0d, 0x06, 0x09, 0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x02, 0x01, 0x05, 0x00,
];
/// OID 1.2.840.113549.1.9.16.1.4 (id-ct-TSTInfo), content bytes only.
const OID_TSTINFO: [u8; 11] = [0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x10, 0x01, 0x04];
const MAX_RESPONSE_BYTES: usize = 256 * 1024;

#[derive(Debug, thiserror::Error)]
pub enum TsaError {
    #[error("ERR_TSA_UNAVAILABLE: {0}")]
    Unavailable(String),
    #[error("ERR_TSA_REJECTED: PKIStatus {0}")]
    Rejected(i64),
    #[error("ERR_TSA_MALFORMED_RESPONSE: {0}")]
    Malformed(&'static str),
    #[error("ERR_TSA_IMPRINT_MISMATCH")]
    ImprintMismatch,
    #[error("ERR_TSA_NONCE_MISMATCH")]
    NonceMismatch,
}

pub struct TimeStampToken {
    pub der: Vec<u8>,
    pub gen_time: String,
}

// ---------- DER helpers ----------

fn der_len(len: usize, out: &mut Vec<u8>) {
    if len < 0x80 {
        out.push(u8::try_from(len).unwrap_or(0));
    } else {
        let bytes = len.to_be_bytes();
        let first = bytes.iter().position(|b| *b != 0).unwrap_or(bytes.len() - 1);
        out.push(0x80 | u8::try_from(bytes.len() - first).unwrap_or(0));
        out.extend_from_slice(&bytes[first..]);
    }
}

fn tlv(tag: u8, content: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(content.len() + 6);
    out.push(tag);
    der_len(content.len(), &mut out);
    out.extend_from_slice(content);
    out
}

fn positive_integer(bytes: &[u8]) -> Vec<u8> {
    let trimmed = {
        let start = bytes.iter().position(|b| *b != 0).unwrap_or(bytes.len().saturating_sub(1));
        &bytes[start..]
    };
    let mut content = Vec::with_capacity(trimmed.len() + 1);
    if trimmed.first().is_some_and(|b| b & 0x80 != 0) {
        content.push(0);
    }
    content.extend_from_slice(trimmed);
    tlv(0x02, &content)
}

pub fn build_request(sha256: &[u8; 32], nonce: &[u8; 16]) -> Vec<u8> {
    let mut imprint = SHA256_ALG_ID.to_vec();
    imprint.extend_from_slice(&tlv(0x04, sha256));
    let mut body = tlv(0x02, &[0x01]);
    body.extend_from_slice(&tlv(0x30, &imprint));
    body.extend_from_slice(&positive_integer(nonce));
    body.extend_from_slice(&tlv(0x01, &[0xff])); // certReq TRUE
    tlv(0x30, &body)
}

struct Tlv<'a> {
    tag: u8,
    content: &'a [u8],
    raw: &'a [u8],
}

fn read(input: &[u8]) -> Result<(Tlv<'_>, &[u8]), TsaError> {
    let bad = TsaError::Malformed("truncated DER");
    let (&tag, rest) = input.split_first().ok_or(TsaError::Malformed("empty DER"))?;
    if tag & 0x1f == 0x1f {
        return Err(TsaError::Malformed("multi-byte tags unsupported"));
    }
    let (&l0, mut rest) = rest.split_first().ok_or(bad)?;
    let len = if l0 < 0x80 {
        usize::from(l0)
    } else {
        let n = usize::from(l0 & 0x7f);
        if n == 0 || n > 4 {
            return Err(TsaError::Malformed("indefinite or oversized DER length"));
        }
        if rest.len() < n {
            return Err(TsaError::Malformed("truncated DER length"));
        }
        let mut v = 0usize;
        for b in &rest[..n] {
            v = (v << 8) | usize::from(*b);
        }
        rest = &rest[n..];
        v
    };
    if rest.len() < len {
        return Err(TsaError::Malformed("DER content exceeds buffer"));
    }
    let header_len = input.len() - rest.len();
    let t = Tlv { tag, content: &rest[..len], raw: &input[..header_len + len] };
    Ok((t, &rest[len..]))
}

fn expect<'a>(input: &'a [u8], tag: u8, what: &'static str) -> Result<(Tlv<'a>, &'a [u8]), TsaError> {
    let (t, rest) = read(input)?;
    if t.tag != tag {
        return Err(TsaError::Malformed(what));
    }
    Ok((t, rest))
}

fn small_int(content: &[u8]) -> i64 {
    content.iter().take(8).fold(0i64, |acc, b| (acc << 8) | i64::from(*b))
}

fn strip_leading_zeros(b: &[u8]) -> &[u8] {
    let start = b.iter().position(|x| *x != 0).unwrap_or(b.len());
    &b[start..]
}

/// Parses and validates a DER `TimeStampResp`, returning the embedded token.
pub fn parse_response(resp: &[u8], sha256: &[u8; 32], nonce: &[u8; 16]) -> Result<TimeStampToken, TsaError> {
    let (outer, _) = expect(resp, 0x30, "TimeStampResp not a SEQUENCE")?;
    let (status_info, rest) = expect(outer.content, 0x30, "PKIStatusInfo missing")?;
    let (status, _) = expect(status_info.content, 0x02, "PKIStatus missing")?;
    let status = small_int(status.content);
    if status != 0 && status != 1 {
        return Err(TsaError::Rejected(status));
    }
    let (token, _) = expect(rest, 0x30, "TimeStampToken missing")?;

    // ContentInfo { contentType, [0] EXPLICIT SignedData }
    let (_ct, rest) = expect(token.content, 0x06, "ContentInfo.contentType missing")?;
    let (explicit, _) = expect(rest, 0xa0, "ContentInfo.content missing")?;
    let (signed_data, _) = expect(explicit.content, 0x30, "SignedData missing")?;
    let (_ver, rest) = expect(signed_data.content, 0x02, "SignedData.version missing")?;
    let (_algs, rest) = expect(rest, 0x31, "SignedData.digestAlgorithms missing")?;
    let (encap, _) = expect(rest, 0x30, "encapContentInfo missing")?;
    let (ect, rest) = expect(encap.content, 0x06, "eContentType missing")?;
    if ect.content != OID_TSTINFO {
        return Err(TsaError::Malformed("eContentType is not id-ct-TSTInfo"));
    }
    let (econtent, _) = expect(rest, 0xa0, "eContent missing")?;
    let (octets, _) = expect(econtent.content, 0x04, "eContent OCTET STRING missing")?;

    // TSTInfo
    let (tst, _) = expect(octets.content, 0x30, "TSTInfo not a SEQUENCE")?;
    let (_v, rest) = expect(tst.content, 0x02, "TSTInfo.version missing")?;
    let (_policy, rest) = expect(rest, 0x06, "TSTInfo.policy missing")?;
    let (imprint, rest) = expect(rest, 0x30, "TSTInfo.messageImprint missing")?;
    let (alg, irest) = expect(imprint.content, 0x30, "imprint algorithm missing")?;
    let (hashed, _) = expect(irest, 0x04, "imprint hash missing")?;
    // SHA-256 AlgorithmIdentifier with NULL parameters, or with parameters absent (RFC 5754).
    const SHA256_NO_PARAMS: [u8; 13] = [0x30, 0x0b, 0x06, 0x09, 0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x02, 0x01];
    if alg.raw != SHA256_ALG_ID && alg.raw != SHA256_NO_PARAMS {
        return Err(TsaError::ImprintMismatch);
    }
    if hashed.content != sha256 {
        return Err(TsaError::ImprintMismatch);
    }
    let (_serial, rest) = expect(rest, 0x02, "TSTInfo.serialNumber missing")?;
    let (gen_time, mut rest) = expect(rest, 0x18, "TSTInfo.genTime missing")?;

    // Optional: accuracy (SEQUENCE), ordering (BOOLEAN), nonce (INTEGER), tsa [0], extensions [1].
    let mut seen_nonce = None;
    while !rest.is_empty() {
        let (t, r) = read(rest)?;
        if t.tag == 0x02 {
            seen_nonce = Some(t.content);
        }
        rest = r;
    }
    match seen_nonce {
        Some(n) if strip_leading_zeros(n) == strip_leading_zeros(nonce) => {}
        _ => return Err(TsaError::NonceMismatch),
    }

    Ok(TimeStampToken {
        der: token.raw.to_vec(),
        gen_time: String::from_utf8_lossy(gen_time.content).into_owned(),
    })
}

pub async fn timestamp(client: &reqwest::Client, tsa_url: &str, sha256: &[u8; 32]) -> Result<TimeStampToken, TsaError> {
    let mut nonce = [0u8; 16];
    rand::rngs::OsRng
        .try_fill_bytes(&mut nonce)
        .map_err(|e| TsaError::Unavailable(format!("OS RNG: {e}")))?;
    let req = build_request(sha256, &nonce);
    let resp = client
        .post(tsa_url)
        .header("Content-Type", "application/timestamp-query")
        .header("Accept", "application/timestamp-reply")
        .timeout(Duration::from_secs(10))
        .body(req)
        .send()
        .await
        .map_err(|e| TsaError::Unavailable(e.to_string()))?;
    if !resp.status().is_success() {
        return Err(TsaError::Unavailable(format!("HTTP {}", resp.status())));
    }
    let body = resp.bytes().await.map_err(|e| TsaError::Unavailable(e.to_string()))?;
    if body.len() > MAX_RESPONSE_BYTES {
        return Err(TsaError::Malformed("response exceeds 256 KiB"));
    }
    parse_response(&body, sha256, &nonce)
}

#[cfg(test)]
pub mod tests {
    use super::*;

    /// Builds a structurally valid (unsigned) TimeStampResp for parser tests.
    pub fn fake_response(status: u8, sha256: &[u8; 32], nonce: &[u8; 16]) -> Vec<u8> {
        let mut imprint = SHA256_ALG_ID.to_vec();
        imprint.extend_from_slice(&tlv(0x04, sha256));
        let mut tst = tlv(0x02, &[1]);
        tst.extend_from_slice(&tlv(0x06, &[0x2a, 0x03]));
        tst.extend_from_slice(&tlv(0x30, &imprint));
        tst.extend_from_slice(&tlv(0x02, &[0x42]));
        tst.extend_from_slice(&tlv(0x18, b"20261204090000Z"));
        tst.extend_from_slice(&positive_integer(nonce));
        let tst = tlv(0x30, &tst);
        let mut encap = tlv(0x06, &OID_TSTINFO);
        encap.extend_from_slice(&tlv(0xa0, &tlv(0x04, &tst)));
        let mut sd = tlv(0x02, &[3]);
        sd.extend_from_slice(&tlv(0x31, &SHA256_ALG_ID));
        sd.extend_from_slice(&tlv(0x30, &encap));
        sd.extend_from_slice(&tlv(0x31, &[]));
        let mut ci = tlv(0x06, &[0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x07, 0x02]);
        ci.extend_from_slice(&tlv(0xa0, &tlv(0x30, &sd)));
        let mut resp = tlv(0x30, &tlv(0x02, &[status]));
        resp.extend_from_slice(&tlv(0x30, &ci));
        tlv(0x30, &resp)
    }

    #[test]
    fn request_is_well_formed_der() {
        let req = build_request(&[0xab; 32], &[0xff; 16]);
        let (seq, rest) = read(&req).expect("outer");
        assert!(rest.is_empty());
        assert_eq!(seq.tag, 0x30);
    }

    #[test]
    fn accepts_matching_token_and_rejects_mismatches() {
        let h = [0x11u8; 32];
        let n = [0x80u8; 16];
        let ok = parse_response(&fake_response(0, &h, &n), &h, &n).expect("granted");
        assert_eq!(ok.gen_time, "20261204090000Z");
        assert!(matches!(parse_response(&fake_response(0, &h, &n), &[0x22; 32], &n), Err(TsaError::ImprintMismatch)));
        assert!(matches!(parse_response(&fake_response(0, &h, &n), &h, &[1; 16]), Err(TsaError::NonceMismatch)));
        assert!(matches!(parse_response(&fake_response(2, &h, &n), &h, &n), Err(TsaError::Rejected(2))));
    }
}
