#![forbid(unsafe_code)]

use tokio::{fs, net::TcpListener};
use tokio_stream::wrappers::TcpListenerStream;
use tonic::transport::{Certificate, Identity, Server, ServerTlsConfig};

// The generated docs preserve the protobuf comment formatting.
#[allow(clippy::doc_lazy_continuation)]
mod vault {
    tonic::include_proto!("accmis.vault.v1");
}

use vault::sovereign_vault_service_server::{SovereignVaultService, SovereignVaultServiceServer};

struct Vault;

// The repository does not implement the vault operations yet. The generated
// defaults return UNIMPLEMENTED until each operation has a real handler.
impl SovereignVaultService for Vault {}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    if std::env::var("VAULT_ALLOW_UNIMPLEMENTED").as_deref() != Ok("1") {
        return Err("vault service is not implemented".into());
    }

    let addr = std::env::var("GRPC_LISTEN_ADDR").unwrap_or_else(|_| "0.0.0.0:50051".into());
    let cert = fs::read("/run/vault-tls/server.crt").await?;
    let key = fs::read("/run/vault-tls/server.key").await?;
    let ca = fs::read("/run/vault-tls/client-ca.crt").await?;
    let tls = ServerTlsConfig::new()
        .identity(Identity::from_pem(cert, key))
        .client_ca_root(Certificate::from_pem(ca));
    // The AWS SDK also enables aws-lc; select the provider used by tonic.
    rustls::crypto::ring::default_provider()
        .install_default()
        .map_err(|_| std::io::Error::other("rustls crypto provider already installed"))?;
    let mut server = Server::builder().tls_config(tls)?;
    let listener = TcpListener::bind(&addr).await?;
    let router = server.add_service(SovereignVaultServiceServer::new(Vault));

    println!(
        "accmis-crypto-vault development gRPC listener bound on {}; vault RPCs are unimplemented",
        listener.local_addr()?
    );
    router
        .serve_with_incoming(TcpListenerStream::new(listener))
        .await?;
    Ok(())
}
