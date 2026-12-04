//! Strict, fail-closed runtime configuration (M-10, M-15, M-16, critical mTLS regression).

use std::net::SocketAddr;
use std::path::PathBuf;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum VaultMode {
    /// Default. Requires persistent keys, an RFC 3161 TSA and mTLS.
    Production,
    /// Explicit opt-in only (`VAULT_MODE=development`): public dev keys and optional TSA allowed.
    Development,
}

#[derive(Debug, Clone)]
pub struct TlsPaths {
    pub cert: PathBuf,
    pub key: PathBuf,
    pub client_ca: PathBuf,
}

#[derive(Debug, Clone)]
pub struct VaultConfig {
    pub mode: VaultMode,
    pub grpc_addr: SocketAddr,
    pub health_addr: SocketAddr,
    /// `None` only when development mode AND `VAULT_INSECURE_PLAINTEXT=1` are both set.
    pub tls: Option<TlsPaths>,
    pub s3_endpoint: String,
    pub bucket: String,
    pub tsa_url: Option<String>,
    pub k_anonymity_floor: i64,
    pub tile_cache_bytes: usize,
    pub oidc: Option<OidcConfig>,
}

#[derive(Debug, Clone)]
pub struct OidcConfig {
    pub issuer: String,
    pub jwks_url: String,
    pub audience: String,
    pub approval_acr: String,
}

fn env_nonempty(name: &str) -> Option<String> {
    std::env::var(name).ok().map(|v| v.trim().to_string()).filter(|v| !v.is_empty())
}

/// Parses a listen address strictly. An invalid value is a startup error: silently falling
/// back to `0.0.0.0` would widen a loopback-only deployment to every interface (M-10).
pub fn parse_listen_addr(var: &str, raw: Option<String>, default: &str) -> Result<SocketAddr, String> {
    let value = raw.unwrap_or_else(|| default.to_string());
    value
        .parse::<SocketAddr>()
        .map_err(|e| format!("{var}={value:?} is not a valid host:port socket address: {e}"))
}

impl VaultConfig {
    pub fn from_env() -> Result<Self, String> {
        let mode = match env_nonempty("VAULT_MODE").as_deref() {
            None | Some("production") => VaultMode::Production,
            Some("development") => VaultMode::Development,
            Some(other) => return Err(format!("VAULT_MODE={other:?} must be 'production' or 'development'")),
        };

        // GRPC_LISTEN_ADDR keeps its original meaning (interface AND port). VAULT_GRPC_PORT is
        // only consulted when GRPC_LISTEN_ADDR is absent, preserving the legacy default.
        let legacy_default = match env_nonempty("VAULT_GRPC_PORT") {
            Some(p) => {
                let port: u16 = p.parse().map_err(|_| format!("VAULT_GRPC_PORT={p:?} is not a port"))?;
                format!("0.0.0.0:{port}")
            }
            None => "0.0.0.0:50051".to_string(),
        };
        let grpc_addr = parse_listen_addr("GRPC_LISTEN_ADDR", env_nonempty("GRPC_LISTEN_ADDR"), &legacy_default)?;
        let health_addr =
            parse_listen_addr("VAULT_HEALTH_LISTEN_ADDR", env_nonempty("VAULT_HEALTH_LISTEN_ADDR"), "0.0.0.0:8080")?;

        let insecure = env_nonempty("VAULT_INSECURE_PLAINTEXT").as_deref() == Some("1");
        let tls = if insecure {
            if mode == VaultMode::Production {
                return Err("VAULT_INSECURE_PLAINTEXT=1 is forbidden in production mode (mTLS is mandatory)".into());
            }
            None
        } else {
            let dir = PathBuf::from(env_nonempty("VAULT_TLS_DIR").unwrap_or_else(|| "/run/vault-tls".into()));
            Some(TlsPaths {
                cert: dir.join("server.crt"),
                key: dir.join("server.key"),
                client_ca: dir.join("client-ca.crt"),
            })
        };

        let tsa_url = env_nonempty("VAULT_TSA_URL");
        if mode == VaultMode::Production && tsa_url.is_none() {
            return Err("VAULT_TSA_URL is required in production: s.106B seals need an RFC 3161 timestamp".into());
        }

        let k_anonymity_floor = match env_nonempty("K_ANONYMITY_MIN_CELL_SIZE") {
            Some(v) => v
                .parse::<i64>()
                .map_err(|_| format!("K_ANONYMITY_MIN_CELL_SIZE={v:?} is not an integer"))?
                .max(5),
            None => 5,
        };

        let tile_cache_bytes = match env_nonempty("VAULT_TILE_CACHE_BYTES") {
            Some(v) => v.parse::<usize>().map_err(|_| format!("VAULT_TILE_CACHE_BYTES={v:?} invalid"))?,
            None => 256 * 1024 * 1024,
        };

        let oidc = match (env_nonempty("KEYCLOAK_ISSUER_URL"), env_nonempty("KEYCLOAK_JWKS_URL")) {
            (Some(issuer), Some(jwks_url)) => Some(OidcConfig {
                jwks_url,
                audience: env_nonempty("KEYCLOAK_API_AUDIENCE").unwrap_or_else(|| "accmis-core-go-api".into()),
                approval_acr: env_nonempty("VAULT_APPROVAL_REQUIRED_ACR").unwrap_or_else(|| "mfa".into()),
                issuer,
            }),
            _ => None,
        };

        Ok(Self {
            mode,
            grpc_addr,
            health_addr,
            tls,
            s3_endpoint: env_nonempty("SEAWEED_S3_ENDPOINT")
                .or_else(|| env_nonempty("SEAWEEDFS_S3_ENDPOINT"))
                .unwrap_or_else(|| "http://seaweedfs:8333".into()),
            bucket: env_nonempty("SEAWEED_WORM_BUCKET")
                .or_else(|| env_nonempty("SEAWEEDFS_WORM_BUCKET"))
                .unwrap_or_else(|| "accmis-sec106b-worm".into()),
            tsa_url,
            k_anonymity_floor,
            tile_cache_bytes,
            oidc,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::parse_listen_addr;

    #[test]
    fn listen_addr_keeps_interface_and_port() {
        let a = parse_listen_addr("X", Some("127.0.0.1:6000".into()), "0.0.0.0:50051").expect("valid");
        assert_eq!(a.to_string(), "127.0.0.1:6000");
    }

    #[test]
    fn invalid_listen_addr_is_an_error_not_a_wildcard_bind() {
        assert!(parse_listen_addr("X", Some("localhost:abc".into()), "0.0.0.0:50051").is_err());
    }
}
