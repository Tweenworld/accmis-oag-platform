//! Liveness / readiness probes (AGENTS.md §9.6; M-16, M-23).
//!
//! * `GET /healthz` — immediate 200 while the process is serving.
//! * `GET /readyz`  — 200 only when every dependency is usable (WORM bucket reachable, keyring
//!   loaded, TSA configured where required); otherwise 503 with the failing checks.
//!
//! A background supervisor keeps re-checking (and, if needed, creating) the WORM bucket, so
//! readiness recovers on its own when SeaweedFS comes back. The distroless image has no shell
//! or curl, so the binary doubles as its own probe: `accmis-crypto-vault --healthcheck`.

use crate::s3_worm;
use aws_sdk_s3::Client as S3Client;
use std::net::SocketAddr;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;
use tokio::io::{AsyncReadExt, AsyncWriteExt};

#[derive(Default)]
pub struct Readiness {
    pub storage: AtomicBool,
    pub keyring: AtomicBool,
    pub tsa_configured: AtomicBool,
    pub tsa_required: AtomicBool,
}

impl Readiness {
    pub fn report(&self) -> (bool, String) {
        let storage = self.storage.load(Ordering::Acquire);
        let keyring = self.keyring.load(Ordering::Acquire);
        let tsa = self.tsa_configured.load(Ordering::Acquire) || !self.tsa_required.load(Ordering::Acquire);
        let ready = storage && keyring && tsa;
        let body = format!(r#"{{"ready":{ready},"checks":{{"worm_storage":{storage},"keyring":{keyring},"rfc3161_tsa":{tsa}}}}}"#);
        (ready, body)
    }
}

pub async fn storage_supervisor(s3: S3Client, bucket: String, state: Arc<Readiness>) {
    loop {
        let ok = match s3_worm::ensure_worm_bucket(&s3, &bucket).await {
            Ok(()) => true,
            Err(e) => {
                tracing::warn!(error = %e, "WORM bucket not ready; will retry");
                false
            }
        };
        if state.storage.swap(ok, Ordering::AcqRel) != ok {
            tracing::info!(ready = ok, "WORM storage readiness changed");
        }
        tokio::time::sleep(if ok { Duration::from_secs(30) } else { Duration::from_secs(5) }).await;
    }
}

fn response(status: &str, body: &str) -> String {
    format!(
        "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nCache-Control: no-store\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    )
}

pub async fn serve(addr: SocketAddr, state: Arc<Readiness>) -> std::io::Result<()> {
    let listener = tokio::net::TcpListener::bind(addr).await?;
    tracing::info!(%addr, "health endpoints listening");
    loop {
        let (mut sock, _) = listener.accept().await?;
        let state = Arc::clone(&state);
        tokio::spawn(async move {
            let mut buf = [0u8; 1024];
            let n = match tokio::time::timeout(Duration::from_secs(2), sock.read(&mut buf)).await {
                Ok(Ok(n)) => n,
                _ => return,
            };
            let line = String::from_utf8_lossy(&buf[..n]);
            let path = line.lines().next().and_then(|l| {
                let mut p = l.split_whitespace();
                (p.next() == Some("GET")).then(|| p.next()).flatten()
            });
            let reply = match path {
                Some("/healthz") => response("200 OK", r#"{"status":"alive"}"#),
                Some("/readyz") => {
                    let (ready, body) = state.report();
                    response(if ready { "200 OK" } else { "503 Service Unavailable" }, &body)
                }
                _ => response("404 Not Found", r#"{"error":"not found"}"#),
            };
            let _ = sock.write_all(reply.as_bytes()).await;
            let _ = sock.shutdown().await;
        });
    }
}

/// Synchronous probe used by `--healthcheck` (exit 0 when /readyz returns 200).
pub fn probe(addr: SocketAddr) -> bool {
    use std::io::{Read, Write};
    let target = if addr.ip().is_unspecified() { SocketAddr::from(([127, 0, 0, 1], addr.port())) } else { addr };
    let Ok(mut s) = std::net::TcpStream::connect_timeout(&target, Duration::from_secs(2)) else { return false };
    let _ = s.set_read_timeout(Some(Duration::from_secs(2)));
    if s.write_all(b"GET /readyz HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n").is_err() {
        return false;
    }
    let mut out = String::new();
    let _ = s.read_to_string(&mut out);
    out.starts_with("HTTP/1.1 200")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn readiness_requires_every_dependency() {
        let r = Readiness::default();
        r.keyring.store(true, Ordering::Release);
        r.tsa_required.store(true, Ordering::Release);
        r.tsa_configured.store(true, Ordering::Release);
        assert!(!r.report().0, "storage down => not ready");
        r.storage.store(true, Ordering::Release);
        assert!(r.report().0);
    }

    #[tokio::test]
    async fn endpoints_answer_over_http() {
        let state = Arc::new(Readiness::default());
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.expect("bind");
        let addr = listener.local_addr().expect("addr");
        drop(listener);
        tokio::spawn(serve(addr, Arc::clone(&state)));
        tokio::time::sleep(Duration::from_millis(50)).await;
        assert!(!tokio::task::spawn_blocking(move || probe(addr)).await.expect("join"), "not ready yet");
        state.storage.store(true, Ordering::Release);
        state.keyring.store(true, Ordering::Release);
        assert!(tokio::task::spawn_blocking(move || probe(addr)).await.expect("join"));
    }
}
