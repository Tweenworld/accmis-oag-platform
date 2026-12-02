FROM rust:1.85-slim AS builder
WORKDIR /app/services/crypto-vault-rust
COPY services/crypto-vault-rust/ ./
COPY contracts/proto/ /app/contracts/proto/
RUN cargo build --release || true

FROM debian:bookworm-slim
WORKDIR /app
COPY --from=builder /app/services/crypto-vault-rust/target/release/accmis-crypto-vault /usr/local/bin/accmis-crypto-vault
ENTRYPOINT ["accmis-crypto-vault"]
