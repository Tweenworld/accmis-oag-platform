FROM rust:1.85-slim AS builder
RUN apt-get update && apt-get install -y --no-install-recommends protobuf-compiler \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app/services/crypto-vault-rust
COPY services/crypto-vault-rust/ ./
COPY contracts/proto/ /app/contracts/proto/
RUN cargo build --release

FROM debian:bookworm-slim
WORKDIR /app
COPY --from=builder /app/services/crypto-vault-rust/target/release/accmis-crypto-vault /usr/local/bin/accmis-crypto-vault
ENTRYPOINT ["accmis-crypto-vault"]
