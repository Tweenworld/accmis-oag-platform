# syntax=docker/dockerfile:1.7

# Release binary is compiled from source here; no pre-built binary is copied in.
# Base images are tag+digest pinned so a rebuild resolves the same layers.
FROM rust:1.100-bookworm@sha256:e8e9a26557403bec5a37ba8b0c3f57ec0992f984ade7dee820071ab418a86b85 AS builder

# Job count is a build argument so constrained CI runners can lower parallelism.
ARG CARGO_BUILD_JOBS=2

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
    cargo build --release --locked -j "${CARGO_BUILD_JOBS}"

# Copy real Rust source and compile final release binary in seconds
COPY services/crypto-vault-rust/src ./src
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/services/crypto-vault-rust/target \
    touch src/main.rs && cargo build --release --locked -j "${CARGO_BUILD_JOBS}" && cp target/release/accmis-crypto-vault /bin/accmis-crypto-vault

FROM gcr.io/distroless/cc-debian12:nonroot@sha256:9dac0a79194e45a7da0158a9c6da57b217585af0786db3845d1f0ec1a0dd182f
COPY --from=builder /bin/accmis-crypto-vault /accmis-crypto-vault
# 50051: mTLS gRPC; 8080: /healthz + /readyz (internal network only)
EXPOSE 50051 8080
ENTRYPOINT ["/accmis-crypto-vault"]
