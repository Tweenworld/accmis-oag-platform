# Local Docker TLS and image-pull troubleshooting

## What this stack pins

All compose images are pinned by tag and digest (see `docker-compose.yml`).
Application images are built locally from source:

- `services/crypto-vault-rust/Dockerfile` builds the release binary with
  `cargo build --release --locked`; the job count is the `CARGO_BUILD_JOBS`
  build argument (`docker compose build --build-arg CARGO_BUILD_JOBS=1`).
- `services/core-go/Dockerfile` builds static `api`/`worker` binaries on
  `golang:1.26-alpine` (tag+digest) and runs them from
  `gcr.io/distroless/static-debian12:nonroot` as uid/gid `65532`.

If Docker cannot pull or build because of a TLS error such as
`x509: certificate signed by unknown authority`, the problem is the host's
Docker daemon or an intercepting TLS proxy, not this repository. Use one of the
two options below.

## Option 1: make Docker trust the intercepting proxy

1. Obtain the root CA certificate used by the proxy (for example
   `proxy-root-ca.crt`).
2. Install it into the Docker daemon trust store:
   - **Docker Desktop (Windows/macOS):** Settings → Resources → Proxies, or
     Settings → Docker Engine, then add the CA under the daemon's TLS settings.
     Restart Docker Desktop.
   - **Linux:** copy the CA to
     `/etc/docker/certs.d/<registry-host>/ca.crt` (for example
     `/etc/docker/certs.d/registry-1.docker.io/ca.crt`) and restart `docker`.
3. Verify:

   ```bash
   docker pull python:3.12-slim
   ```

Do not disable TLS verification (`insecure-registries`, `DOCKER_TLS_VERIFY=0`)
on a shared or government workstation.

## Option 2: pull elsewhere and move the images

On a machine or network that can pull:

```bash
docker pull golang:1.26-alpine
docker pull pgvector/pgvector:pg18
docker pull valkey/valkey:8.1.1-alpine
docker pull nats:2.11.1-alpine
docker pull chrislusf/seaweedfs:3.85
docker pull quay.io/openbao/openbao:2.2.0
docker pull temporalio/auto-setup:1.23.1
docker pull quay.io/keycloak/keycloak:26.8.2
docker pull openpolicyagent/opa:1.4.2-static
docker pull kong:3.9.0
docker pull axllent/mailpit:v1.22.3
docker pull python:3.12-slim
docker save -o accmis-images.tar \
  golang:1.26-alpine pgvector/pgvector:pg18 valkey/valkey:8.1.1-alpine \
  nats:2.11.1-alpine chrislusf/seaweedfs:3.85 quay.io/openbao/openbao:2.2.0 \
  temporalio/auto-setup:1.23.1 quay.io/keycloak/keycloak:26.8.2 \
  openpolicyagent/opa:1.4.2-static kong:3.9.0 axllent/mailpit:v1.22.3 \
  python:3.12-slim
```

Move the tar file, then on the target host:

```bash
docker load -i accmis-images.tar
docker compose build
```

## Development mTLS material

The vault and the Go control plane use mTLS on `crypto-vault-rust:50051`.

```bash
# Git Bash / WSL / Linux
make gen-dev-tls          # or: FORCE=1 bash scripts/gen-dev-tls.sh

# Windows PowerShell
.\scripts\gen-dev-tls.ps1 # set $env:FORCE = "1" to regenerate
```

Outputs go to git-ignored directories:

- `infra/vault-tls/server.crt`, `server.key`, `client-ca.crt`, `server-ca.crt`
- `infra/vault-client-tls/client.crt`, `client.key`, `server-ca.crt`

The server certificate SANs are `crypto-vault-rust`, `localhost`, `127.0.0.1`
and `::1`. Development keys are written world-readable so the distroless
nonroot containers can read bind mounts on Linux; they protect no production
data. Never commit these directories, and never reuse these certificates
outside local development.

## SeaweedFS and OpenBao caveats

- SeaweedFS 3.85 does not implement S3 Object Lock, retention or legal hold.
  `scripts/init-stack.sh` creates the WORM bucket and prints a warning; local
  objects are not immutable. Use an object store that enforces Object Lock in
  `COMPLIANCE` mode for real evidence.
- OpenBao runs in dev mode: in-memory state, fixed root token, and keys lost
  when the container is recreated. The Rust vault therefore uses its explicit
  `VAULT_MODE=development` signing seeds in this stack.
