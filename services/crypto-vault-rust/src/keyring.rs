//! Hybrid Ed25519 + FIPS 204 ML-DSA-65 signing keyring (M-15, M-21, M-22).
//!
//! Key material is ALWAYS a pair of 32-byte seeds:
//! * Ed25519 secret seed (RFC 8032), and
//! * ML-DSA-65 seed ξ (FIPS 204 Algorithm 6, `ML-DSA.KeyGen_internal`).
//!
//! Seeds are resolved in this order (first hit wins, per seed):
//! 1. `VAULT_ED25519_SEED_FILE` / `VAULT_MLDSA65_SEED_FILE` (hex, e.g. OpenBao Agent template or Docker secret)
//! 2. `VAULT_ED25519_SEED_HEX` / `VAULT_MLDSA65_SEED_HEX`
//! 3. OpenBao KV v2 at `$OPENBAO_ADDR/v1/$OPENBAO_KEYRING_PATH` (fields `ed25519_seed_hex`, `mldsa65_seed_hex`)
//!
//! In `VAULT_MODE=production` (the default) a missing or malformed seed aborts startup: the
//! service never silently falls back to publicly derivable or ephemeral keys. Fixed development
//! seeds are only used with an explicit `VAULT_MODE=development`, and every signature produced
//! with them carries a `dev-` key id so it can never be mistaken for a production seal.

use crate::config::VaultMode;
use ed25519_dalek::{Signer as _, Verifier as _};
use ml_dsa::{EncodedVerifyingKey, Keypair as _, MlDsa65, Signature as MlDsaSignature};
use rand::RngCore;
use sha2::{Digest, Sha256};
use std::time::Duration;
use zeroize::Zeroizing;

pub const ED25519_SIG_LEN: usize = 64;

#[derive(Debug, thiserror::Error)]
pub enum KeyringError {
    #[error("ERR_KEYRING_UNAVAILABLE: {0}")]
    Unavailable(String),
    #[error("ERR_KEYRING_SIGN: {0}")]
    Sign(String),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, thiserror::Error)]
pub enum VerifyError {
    #[error("ERR_UNKNOWN_SIGNING_KEY")]
    UnknownKey,
    #[error("ERR_CLASSICAL_SIGNATURE_INVALID")]
    Ed25519Invalid,
    #[error("ERR_PQC_SIGNATURE_INVALID")]
    MlDsaInvalid,
}

/// Public half of a keyring generation. Kept for every trusted generation so artifacts signed
/// before a rotation (or before a restart) still verify.
#[derive(Clone)]
pub struct PublicKeys {
    pub key_id: String,
    ed: ed25519_dalek::VerifyingKey,
    ml: ml_dsa::VerifyingKey<MlDsa65>,
}

impl PublicKeys {
    fn new(ed: ed25519_dalek::VerifyingKey, ml: ml_dsa::VerifyingKey<MlDsa65>, dev: bool) -> Self {
        let mut h = Sha256::new();
        h.update(b"ACCMIS-VAULT-KEYID-v1");
        h.update(ed.as_bytes());
        h.update(ml.encode().as_slice());
        let digest = hex::encode(h.finalize());
        let key_id = if dev { format!("dev-{}", &digest[..28]) } else { digest[..32].to_string() };
        Self { key_id, ed, ml }
    }

    pub fn ed25519_hex(&self) -> String {
        hex::encode(self.ed.as_bytes())
    }

    pub fn mldsa65_hex(&self) -> String {
        hex::encode(self.ml.encode().as_slice())
    }
}

pub struct HybridSignature {
    pub key_id: String,
    pub ed25519: [u8; ED25519_SIG_LEN],
    pub mldsa65: Vec<u8>,
}

pub struct VaultKeyring {
    ed_sk: ed25519_dalek::SigningKey,
    ml_sk: ml_dsa::SigningKey<MlDsa65>,
    current: PublicKeys,
    trusted: Vec<PublicKeys>,
}

const DEV_ED_LABEL: &[u8] = b"ACCMIS-DEVELOPMENT-ONLY-ED25519-SEED";
const DEV_ML_LABEL: &[u8] = b"ACCMIS-DEVELOPMENT-ONLY-MLDSA65-SEED";

impl VaultKeyring {
    /// Builds a keyring directly from seeds (used by tests and by [`Self::load`]).
    pub fn from_seeds(ed_seed: &[u8; 32], ml_seed: &[u8; 32], dev: bool) -> Self {
        let ed_sk = ed25519_dalek::SigningKey::from_bytes(ed_seed);
        let ml_sk = ml_dsa::SigningKey::<MlDsa65>::from_seed(&(*ml_seed).into());
        let current = PublicKeys::new(ed_sk.verifying_key(), ml_sk.verifying_key(), dev);
        Self { ed_sk, ml_sk, trusted: vec![current.clone()], current }
    }

    /// Fixed, publicly known development keyring. Never reachable in production mode.
    pub fn development() -> Self {
        let ed: [u8; 32] = Sha256::digest(DEV_ED_LABEL).into();
        let ml: [u8; 32] = Sha256::digest(DEV_ML_LABEL).into();
        Self::from_seeds(&ed, &ml, true)
    }

    pub async fn load(mode: VaultMode) -> Result<Self, KeyringError> {
        let resolved = resolve_seeds().await;
        let mut keyring = match (resolved, mode) {
            (Ok((ed, ml)), _) => {
                let dev_ed: [u8; 32] = Sha256::digest(DEV_ED_LABEL).into();
                let dev_ml: [u8; 32] = Sha256::digest(DEV_ML_LABEL).into();
                if mode == VaultMode::Production && (*ed == dev_ed || *ml == dev_ml) {
                    return Err(KeyringError::Unavailable(
                        "development seeds must not be used in production".into(),
                    ));
                }
                Self::from_seeds(&ed, &ml, false)
            }
            (Err(e), VaultMode::Production) => return Err(e),
            (Err(e), VaultMode::Development) => {
                tracing::warn!(error = %e, "VAULT_MODE=development: using PUBLIC development signing keys (key id dev-*)");
                Self::development()
            }
        };
        keyring.trusted.extend(load_trusted_public_keys()?);
        tracing::info!(key_id = %keyring.current.key_id, trusted = keyring.trusted.len(), "vault keyring loaded");
        // Public verification keys (safe to publish): operators copy these into the verifier
        // trust list (`VAULT_TRUSTED_KEYS_JSON`) of replicas when the signing generation rotates.
        tracing::info!(
            key_id = %keyring.current.key_id,
            ed25519_pk = %keyring.current.ed25519_hex(),
            mldsa65_pk = %keyring.current.mldsa65_hex(),
            "vault public verification keys"
        );
        Ok(keyring)
    }

    pub fn key_id(&self) -> &str {
        &self.current.key_id
    }

    /// Signs `message` with both algorithms. ML-DSA uses the hedged (randomized) FIPS 204
    /// `ML-DSA.Sign` with `ctx` as the FIPS 204 context string.
    pub fn sign(&self, ctx: &[u8], message: &[u8]) -> Result<HybridSignature, KeyringError> {
        if ctx.len() > 255 {
            return Err(KeyringError::Sign("FIPS 204 context string exceeds 255 bytes".into()));
        }
        let ed = self.ed_sk.sign(message).to_bytes();

        // FIPS 204 Algorithm 2: M' = IntegerToBytes(0,1) || IntegerToBytes(|ctx|,1) || ctx || M,
        // then ML-DSA.Sign_internal(sk, M', rnd) with a fresh 32-byte rnd (hedged variant).
        let mut rnd = Zeroizing::new([0u8; 32]);
        rand::rngs::OsRng
            .try_fill_bytes(rnd.as_mut())
            .map_err(|e| KeyringError::Sign(format!("OS RNG unavailable: {e}")))?;
        let header = [0u8, u8::try_from(ctx.len()).unwrap_or(u8::MAX)];
        let sig = self
            .ml_sk
            .expanded_key()
            .sign_internal(&[&header[..], ctx, message], &(*rnd).into());

        Ok(HybridSignature {
            key_id: self.current.key_id.clone(),
            ed25519: ed,
            mldsa65: sig.encode().to_vec(),
        })
    }

    fn lookup(&self, key_id: &str) -> Result<&PublicKeys, VerifyError> {
        self.trusted.iter().find(|k| k.key_id == key_id).ok_or(VerifyError::UnknownKey)
    }

    pub fn verify_ed25519(&self, key_id: &str, message: &[u8], sig: &[u8]) -> Result<(), VerifyError> {
        let keys = self.lookup(key_id)?;
        let sig = ed25519_dalek::Signature::from_slice(sig).map_err(|_| VerifyError::Ed25519Invalid)?;
        keys.ed.verify(message, &sig).map_err(|_| VerifyError::Ed25519Invalid)
    }

    pub fn verify_mldsa(&self, key_id: &str, ctx: &[u8], message: &[u8], sig: &[u8]) -> Result<(), VerifyError> {
        let keys = self.lookup(key_id)?;
        let sig = MlDsaSignature::<MlDsa65>::try_from(sig).map_err(|_| VerifyError::MlDsaInvalid)?;
        if keys.ml.verify_with_context(message, ctx, &sig) {
            Ok(())
        } else {
            Err(VerifyError::MlDsaInvalid)
        }
    }

    /// Both signatures must verify under the same trusted key generation.
    pub fn verify_hybrid(
        &self,
        key_id: &str,
        ctx: &[u8],
        message: &[u8],
        ed_sig: &[u8],
        ml_sig: &[u8],
    ) -> Result<(), VerifyError> {
        self.verify_ed25519(key_id, message, ed_sig)?;
        self.verify_mldsa(key_id, ctx, message, ml_sig)
    }
}

fn parse_seed(name: &str, raw: &str) -> Result<Zeroizing<[u8; 32]>, KeyringError> {
    let bytes = Zeroizing::new(
        hex::decode(raw.trim()).map_err(|_| KeyringError::Unavailable(format!("{name} is not valid hex")))?,
    );
    let arr: [u8; 32] = bytes
        .as_slice()
        .try_into()
        .map_err(|_| KeyringError::Unavailable(format!("{name} must be exactly 32 bytes")))?;
    Ok(Zeroizing::new(arr))
}

fn seed_from_local(file_var: &str, hex_var: &str) -> Result<Option<Zeroizing<[u8; 32]>>, KeyringError> {
    if let Ok(path) = std::env::var(file_var) {
        let raw = Zeroizing::new(
            std::fs::read_to_string(&path)
                .map_err(|e| KeyringError::Unavailable(format!("{file_var} ({path}) unreadable: {e}")))?,
        );
        return parse_seed(file_var, &raw).map(Some);
    }
    match std::env::var(hex_var) {
        Ok(raw) => parse_seed(hex_var, &Zeroizing::new(raw)).map(Some),
        Err(_) => Ok(None),
    }
}

type SeedPair = (Zeroizing<[u8; 32]>, Zeroizing<[u8; 32]>);

async fn resolve_seeds() -> Result<SeedPair, KeyringError> {
    let ed = seed_from_local("VAULT_ED25519_SEED_FILE", "VAULT_ED25519_SEED_HEX")?;
    let ml = seed_from_local("VAULT_MLDSA65_SEED_FILE", "VAULT_MLDSA65_SEED_HEX")?;
    if let (Some(ed), Some(ml)) = (&ed, &ml) {
        return Ok((ed.clone(), ml.clone()));
    }
    let (bao_ed, bao_ml) = fetch_openbao_seeds().await?;
    Ok((ed.unwrap_or(bao_ed), ml.unwrap_or(bao_ml)))
}

async fn fetch_openbao_seeds() -> Result<SeedPair, KeyringError> {
    let addr = std::env::var("OPENBAO_ADDR")
        .map_err(|_| KeyringError::Unavailable("no seed env/file configured and OPENBAO_ADDR unset".into()))?;
    let token = Zeroizing::new(
        std::env::var("OPENBAO_TOKEN")
            .map_err(|_| KeyringError::Unavailable("OPENBAO_TOKEN unset".into()))?,
    );
    let path = std::env::var("OPENBAO_KEYRING_PATH")
        .unwrap_or_else(|_| "secret/data/accmis/crypto-vault/keyring".to_string());
    let url = format!("{}/v1/{}", addr.trim_end_matches('/'), path.trim_start_matches('/'));

    let client = reqwest::Client::builder()
        .timeout(Duration::from_secs(5))
        .build()
        .map_err(|e| KeyringError::Unavailable(format!("OpenBao client: {e}")))?;
    let resp = client
        .get(&url)
        .header("X-Vault-Token", token.as_str())
        .send()
        .await
        .map_err(|e| KeyringError::Unavailable(format!("OpenBao unreachable: {e}")))?;
    if !resp.status().is_success() {
        return Err(KeyringError::Unavailable(format!("OpenBao {path} returned HTTP {}", resp.status())));
    }
    let body: serde_json::Value = resp
        .json()
        .await
        .map_err(|e| KeyringError::Unavailable(format!("OpenBao response not JSON: {e}")))?;
    let data = &body["data"]["data"];
    let field = |name: &str| -> Result<Zeroizing<[u8; 32]>, KeyringError> {
        let raw = data[name]
            .as_str()
            .ok_or_else(|| KeyringError::Unavailable(format!("OpenBao secret missing field {name}")))?;
        parse_seed(name, raw)
    };
    Ok((field("ed25519_seed_hex")?, field("mldsa65_seed_hex")?))
}

/// Optional verify-only public keys of earlier generations, so key rotation does not orphan
/// previously sealed evidence: `VAULT_TRUSTED_KEYS_JSON=[{"ed25519_pk_hex":"..","mldsa65_pk_hex":".."}]`.
fn load_trusted_public_keys() -> Result<Vec<PublicKeys>, KeyringError> {
    let Ok(raw) = std::env::var("VAULT_TRUSTED_KEYS_JSON") else { return Ok(Vec::new()) };
    let entries: Vec<serde_json::Value> = serde_json::from_str(&raw)
        .map_err(|e| KeyringError::Unavailable(format!("VAULT_TRUSTED_KEYS_JSON: {e}")))?;
    entries
        .iter()
        .map(|e| {
            let bad = || KeyringError::Unavailable("VAULT_TRUSTED_KEYS_JSON entry malformed".into());
            let ed_raw = hex::decode(e["ed25519_pk_hex"].as_str().ok_or_else(bad)?).map_err(|_| bad())?;
            let ed_arr: [u8; 32] = ed_raw.as_slice().try_into().map_err(|_| bad())?;
            let ed = ed25519_dalek::VerifyingKey::from_bytes(&ed_arr).map_err(|_| bad())?;
            let ml_raw = hex::decode(e["mldsa65_pk_hex"].as_str().ok_or_else(bad)?).map_err(|_| bad())?;
            let ml_enc = EncodedVerifyingKey::<MlDsa65>::try_from(ml_raw.as_slice()).map_err(|_| bad())?;
            Ok(PublicKeys::new(ed, ml_dsa::VerifyingKey::<MlDsa65>::decode(&ml_enc), false))
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn kr() -> VaultKeyring {
        VaultKeyring::from_seeds(&[7u8; 32], &[9u8; 32], false)
    }

    #[test]
    fn hybrid_roundtrip_and_tamper_detection() {
        let k = kr();
        let sig = k.sign(b"ACCMIS-TEST-v1", b"statement").expect("sign");
        assert_eq!(sig.mldsa65.len(), 3309, "FIPS 204 ML-DSA-65 signature length");
        k.verify_hybrid(&sig.key_id, b"ACCMIS-TEST-v1", b"statement", &sig.ed25519, &sig.mldsa65)
            .expect("verifies");
        assert_eq!(
            k.verify_mldsa(&sig.key_id, b"ACCMIS-TEST-v1", b"statemenT", &sig.mldsa65),
            Err(VerifyError::MlDsaInvalid)
        );
        assert_eq!(
            k.verify_mldsa(&sig.key_id, b"ACCMIS-OTHER-v1", b"statement", &sig.mldsa65),
            Err(VerifyError::MlDsaInvalid),
            "FIPS 204 context string must bind the statement type"
        );
        assert_eq!(k.verify_ed25519("nope", b"statement", &sig.ed25519), Err(VerifyError::UnknownKey));
    }

    #[test]
    fn hedged_signature_verifies_under_plain_fips204_verifier() {
        // Interop: our manual M' construction must equal FIPS 204 ML-DSA.Sign, i.e. verify
        // with the crate's standard ML-DSA.Verify(pk, M, sig, ctx) entry point.
        let k = kr();
        let sig = k.sign(b"ctx", b"msg").expect("sign");
        let parsed = MlDsaSignature::<MlDsa65>::try_from(sig.mldsa65.as_slice()).expect("decode");
        assert!(k.current.ml.verify_with_context(b"msg", b"ctx", &parsed));
    }

    #[test]
    fn ietf_lamps_mldsa65_seed_vector_derives_expected_public_key() {
        // draft-ietf-lamps-dilithium-certificates example: seed = 0x00..0x1f. The expected
        // public key is the subjectPublicKey of examples/ML-DSA-65.pub (SHA-256 below).
        let seed: [u8; 32] = core::array::from_fn(|i| u8::try_from(i).unwrap_or(0));
        let sk = ml_dsa::SigningKey::<MlDsa65>::from_seed(&seed.into());
        let pk = sk.verifying_key().encode();
        assert_eq!(pk.len(), 1952);
        let expected = include_str!("../tests/fixtures/ML-DSA-65.pub.sha256").trim();
        assert_eq!(hex::encode(Sha256::digest(pk.as_slice())), expected);
    }

    #[test]
    fn production_mode_rejects_missing_keys() {
        // No seed env vars are set in the test environment and OPENBAO_ADDR is unset.
        let rt = tokio::runtime::Builder::new_current_thread().enable_all().build().expect("rt");
        // SAFETY of env: tests in this module do not set these variables.
        if std::env::var("VAULT_ED25519_SEED_HEX").is_err() && std::env::var("OPENBAO_ADDR").is_err() {
            assert!(rt.block_on(VaultKeyring::load(VaultMode::Production)).is_err());
            let dev = rt.block_on(VaultKeyring::load(VaultMode::Development)).expect("dev keyring");
            assert!(dev.key_id().starts_with("dev-"));
        }
    }
}
