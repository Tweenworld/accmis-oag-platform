# syntax=docker/dockerfile:1.7

FROM rust:1.100-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends protobuf-compiler && rm -rf /var/lib/apt/lists/*
WORKDIR /src

# Copy Protobuf contract + Cargo manifests first to cache dependency compilation
COPY contracts/proto ./contracts/proto
COPY services/crypto-vault-rust/.cargo ./services/crypto-vault-rust/.cargo
COPY services/crypto-vault-rust/Cargo.toml services/crypto-vault-rust/Cargo.lock services/crypto-vault-rust/build.rs ./services/crypto-vault-rust/
RUN mkdir -p ./services/crypto-vault-rust/src && echo "fn main() {}" > ./services/crypto-vault-rust/src/main.rs

WORKDIR /src/services/crypto-vault-rust
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/services/crypto-vault-rust/target \
    cargo build --release --locked

# Copy real Rust source and compile final release binary in seconds
COPY services/crypto-vault-rust/src ./src
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/services/crypto-vault-rust/target \
    touch src/main.rs && cargo build --release --locked && cp target/release/accmis-crypto-vault /bin/accmis-crypto-vault

FROM gcr.io/distroless/cc-debian12:nonroot
COPY --from=builder /bin/accmis-crypto-vault /accmis-crypto-vault
# 50051: mTLS gRPC; 8080: /healthz + /readyz (internal network only)
EXPOSE 50051 8080
ENTRYPOINT ["/accmis-crypto-vault"]
