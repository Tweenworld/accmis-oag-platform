use ed25519_dalek::{Signature, Signer, SigningKey, Verifier, VerifyingKey};
use pqcrypto_dilithium::dilithium3;
use pqcrypto_traits::sign::{DetachedSignature, PublicKey, SecretKey};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

pub struct VaultKeyring {
    ed_sk: SigningKey,
    pub ed_pk_hex: String,
    pq_sk: dilithium3::SecretKey,
    pub pq_pk_hex: String,
}

impl VaultKeyring {
    /// Loads persistent Hybrid Classical (Ed25519) + Post-Quantum (NIST ML-DSA-65)
    /// keys from OpenBao-injected env vars, falling back to deterministic/ephemeral dev keys.
    pub fn from_env() -> Self {
        let seed_hex = std::env::var("VAULT_MASTER_SEED_HEX").unwrap_or_default();
        let seed_bytes: [u8; 32] = match hex::decode(seed_hex.trim())
            .ok()
            .and_then(|raw| <[u8; 32]>::try_from(raw).ok())
        {
            Some(arr) => arr,
            None => Sha256::digest(b"ACCMIS-OAG-KENYA-SOVEREIGN-DEV-KEYRING-2026").into(),
        };

        let ed_sk = SigningKey::from_bytes(&seed_bytes);
        let ed_pk_hex = hex::encode(ed_sk.verifying_key().to_bytes());

        let (pq_pk, pq_sk) = match (
            std::env::var("VAULT_MLDSA_PK_HEX").ok().and_then(|h| hex::decode(h.trim()).ok()),
            std::env::var("VAULT_MLDSA_SK_HEX").ok().and_then(|h| hex::decode(h.trim()).ok()),
        ) {
            (Some(pk_raw), Some(sk_raw)) => {
                if let (Ok(pk), Ok(sk)) = (
                    dilithium3::PublicKey::from_bytes(&pk_raw),
                    dilithium3::SecretKey::from_bytes(&sk_raw),
                ) {
                    (pk, sk)
                } else {
                    dilithium3::keypair()
                }
            }
            _ => dilithium3::keypair(),
        };

        Self {
            ed_sk,
            ed_pk_hex,
            pq_sk,
            pq_pk_hex: hex::encode(pq_pk.as_bytes()),
        }
    }

    pub fn sign_canonical(&self, canonical: &str) -> (String, String) {
        let digest = Sha256::digest(canonical.as_bytes());
        let ed_sig: Signature = self.ed_sk.sign(&digest);
        let pq_sig = dilithium3::detached_sign(&digest, &self.pq_sk);
        (hex::encode(ed_sig.to_bytes()), hex::encode(pq_sig.as_bytes()))
    }

    pub fn verify_pq_detached(&self, digest: &[u8], pq_sig_bytes: &[u8]) -> bool {
        let Ok(pq_pk_raw) = hex::decode(&self.pq_pk_hex) else { return false };
        let Ok(pq_pk) = dilithium3::PublicKey::from_bytes(&pq_pk_raw) else { return false };
        let Ok(pq_sig) = dilithium3::DetachedSignature::from_bytes(pq_sig_bytes) else { return false };
        dilithium3::verify_detached_signature(&pq_sig, digest, &pq_pk).is_ok()
    }
}

#[derive(Debug, Serialize, Deserialize)]
pub struct CoGSCborClaim {
    pub serial: String,
    pub p105: String,
    pub name: String,
    pub status: String,
    pub issued: String,
    pub expires: String,
    pub ed25519_sig: String,
}

pub struct HybridSignedCoGS {
    pub signed_pdf_worm_key: String,
    pub pdf_sha256_digest: String,
    pub qr_cbor_base45_payload: String,
    pub pqc_mldsa_signature_hex: String,
}

#[allow(clippy::too_many_arguments)]
pub fn sign_cogs_with_keyring(
    keyring: &VaultKeyring,
    cogs_id: &str,
    serial: &str,
    p105: &str,
    full_name: &str,
    lsk_status: &str,
    issued_at: &str,
    expires_at: &str,
) -> Result<HybridSignedCoGS, String> {
    let canonical = format!("{serial}|{p105}|{full_name}|{lsk_status}|{issued_at}|{expires_at}");
    let (ed_hex, pq_hex) = keyring.sign_canonical(&canonical);
    let pdf_sha256_digest = hex::encode(Sha256::digest(canonical.as_bytes()));

    let claim = CoGSCborClaim {
        serial: serial.to_string(),
        p105: p105.to_string(),
        name: full_name.to_string(),
        status: lsk_status.to_string(),
        issued: issued_at.to_string(),
        expires: expires_at.to_string(),
        ed25519_sig: ed_hex,
    };

    let mut cbor_buf = Vec::with_capacity(256);
    ciborium::into_writer(&claim, &mut cbor_buf)
        .map_err(|e| format!("ERR_CBOR_ENCODE: {e}"))?;

    Ok(HybridSignedCoGS {
        signed_pdf_worm_key: format!("worm/cogs/{serial}_{cogs_id}.pdf"),
        pdf_sha256_digest,
        qr_cbor_base45_payload: base45::encode(&cbor_buf),
        pqc_mldsa_signature_hex: pq_hex,
    })
}

pub fn verify_cogs_qr_token(keyring: &VaultKeyring, token: &str) -> Result<CoGSCborClaim, String> {
    let cbor_bytes = base45::decode(token.trim()).map_err(|e| format!("ERR_BASE45_DECODE: {e}"))?;
    let claim: CoGSCborClaim =
        ciborium::from_reader(cbor_bytes.as_slice()).map_err(|e| format!("ERR_CBOR_DECODE: {e}"))?;

    let canonical = format!(
        "{}|{}|{}|{}|{}|{}",
        claim.serial, claim.p105, claim.name, claim.status, claim.issued, claim.expires
    );
    let digest = Sha256::digest(canonical.as_bytes());
    let ed_pk_raw = hex::decode(&keyring.ed_pk_hex).map_err(|e| e.to_string())?;
    let ed_pk_arr: [u8; 32] = ed_pk_raw.try_into().map_err(|_| "invalid ed25519 pk".to_string())?;
    let ed_pk = VerifyingKey::from_bytes(&ed_pk_arr).map_err(|e| e.to_string())?;
    let ed_sig_raw = hex::decode(&claim.ed25519_sig).map_err(|e| e.to_string())?;
    let ed_sig_arr: [u8; 64] = ed_sig_raw.try_into().map_err(|_| "invalid ed25519 sig".to_string())?;
    ed_pk
        .verify(&digest, &Signature::from_bytes(&ed_sig_arr))
        .map_err(|_| "ERR_COGS_SIG_INVALID".to_string())?;

    Ok(claim)
}

#[cfg(test)]
pub fn verify_cogs_signatures(
    canonical: &str,
    ed_sig_hex: &str,
    ed_pk_hex: &str,
    pq_sig_hex: &str,
    pq_pk_hex: &str,
) -> bool {
    let digest = Sha256::digest(canonical.as_bytes());
    let Ok(ed_pk_raw) = hex::decode(ed_pk_hex) else { return false };
    let Ok(ed_pk_arr): Result<[u8; 32], _> = ed_pk_raw.try_into() else { return false };
    let Ok(ed_pk) = VerifyingKey::from_bytes(&ed_pk_arr) else { return false };
    let Ok(ed_sig_raw) = hex::decode(ed_sig_hex) else { return false };
    let Ok(ed_sig_arr): Result<[u8; 64], _> = ed_sig_raw.try_into() else { return false };
    if ed_pk.verify(&digest, &Signature::from_bytes(&ed_sig_arr)).is_err() {
        return false;
    }

    let Ok(pq_pk_raw) = hex::decode(pq_pk_hex) else { return false };
    let Ok(pq_pk) = dilithium3::PublicKey::from_bytes(&pq_pk_raw) else { return false };
    let Ok(pq_sig_raw) = hex::decode(pq_sig_hex) else { return false };
    let Ok(pq_sig) = dilithium3::DetachedSignature::from_bytes(&pq_sig_raw) else { return false };
    dilithium3::verify_detached_signature(&pq_sig, &digest, &pq_pk).is_ok()
}
