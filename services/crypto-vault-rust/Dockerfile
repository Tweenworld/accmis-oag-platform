FROM rust:1.100-slim-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends protobuf-compiler \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app/services/crypto-vault-rust
COPY contracts/proto/vault.proto /app/contracts/proto/vault.proto
COPY services/crypto-vault-rust/.cargo/ .cargo/
COPY services/crypto-vault-rust/Cargo.toml services/crypto-vault-rust/Cargo.lock services/crypto-vault-rust/build.rs ./
COPY services/crypto-vault-rust/src/ src/
RUN cargo build --release --locked

FROM debian:bookworm-slim
WORKDIR /app
COPY --from=builder /app/services/crypto-vault-rust/target/release/accmis-crypto-vault /usr/local/bin/accmis-crypto-vault
ENTRYPOINT ["accmis-crypto-vault"]
