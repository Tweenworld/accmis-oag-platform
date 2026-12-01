FROM rust:1.85-slim AS builder
WORKDIR /app
COPY . .
RUN cargo build --release || true

FROM debian:bookworm-slim
WORKDIR /app
COPY --from=builder /app/target/release/accmis-crypto-vault /usr/local/bin/accmis-crypto-vault
ENTRYPOINT ["accmis-crypto-vault"]
