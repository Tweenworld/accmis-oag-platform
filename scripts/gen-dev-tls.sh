#!/usr/bin/env bash
# Generates throw-away mTLS material for the local Docker stack.
#
# Outputs (both directories are git-ignored):
#   infra/vault-tls/        server.crt  server.key  client-ca.crt  server-ca.crt
#   infra/vault-client-tls/ client.crt  client.key  server-ca.crt  client-ca.crt
#
# FORCE=1 overwrites existing files. These keys are development-only: they are
# written world-readable so the distroless nonroot vault/API containers can read
# bind-mounted files on Linux. Production keys belong in OpenBao or Docker secrets.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SERVER_DIR="${VAULT_TLS_DIR:-$ROOT_DIR/infra/vault-tls}"
CLIENT_DIR="${VAULT_CLIENT_TLS_DIR:-$ROOT_DIR/infra/vault-client-tls}"
DAYS="${DAYS:-825}"
FORCE="${FORCE:-0}"

if ! command -v openssl >/dev/null 2>&1; then
  echo "ERROR: openssl is required but was not found on PATH." >&2
  exit 1
fi

# Some Windows installs export OPENSSL_CONF to a path that does not exist
# (for example a PostgreSQL ODBC directory), which makes every openssl call
# fail before it parses arguments. Fall back to the compiled-in default.
if [ -n "${OPENSSL_CONF:-}" ] && [ ! -f "${OPENSSL_CONF}" ]; then
  unset OPENSSL_CONF
fi

mkdir -p "$SERVER_DIR" "$CLIENT_DIR"

if [ "$FORCE" != "1" ] && [ -s "$SERVER_DIR/server.crt" ] && [ -s "$CLIENT_DIR/client.crt" ]; then
  echo "==> TLS material already exists in $SERVER_DIR and $CLIENT_DIR (set FORCE=1 to regenerate)."
  exit 0
fi

WORK_DIR="$(mktemp -d)"
cleanup() { rm -rf "$WORK_DIR"; }
trap cleanup EXIT

echo "==> Generating development server CA and crypto-vault-rust server certificate..."
openssl req -x509 -newkey rsa:3072 -nodes -sha256 -days "$DAYS" \
  -keyout "$WORK_DIR/server-ca.key" -out "$SERVER_DIR/server-ca.crt" \
  -subj "/CN=ACCMIS Development Vault Server CA" >/dev/null 2>&1

openssl req -newkey rsa:3072 -nodes -sha256 \
  -keyout "$SERVER_DIR/server.key" -out "$WORK_DIR/server.csr" \
  -subj "/CN=crypto-vault-rust" >/dev/null 2>&1

cat >"$WORK_DIR/server.ext" <<'EOF'
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = DNS:crypto-vault-rust, DNS:localhost, IP:127.0.0.1, IP:::1
EOF

openssl x509 -req -sha256 -days "$DAYS" \
  -in "$WORK_DIR/server.csr" \
  -CA "$SERVER_DIR/server-ca.crt" -CAkey "$WORK_DIR/server-ca.key" -CAcreateserial \
  -extfile "$WORK_DIR/server.ext" -out "$SERVER_DIR/server.crt" >/dev/null 2>&1

echo "==> Generating development client CA and accmis-core-go client certificate..."
openssl req -x509 -newkey rsa:3072 -nodes -sha256 -days "$DAYS" \
  -keyout "$WORK_DIR/client-ca.key" -out "$CLIENT_DIR/client-ca.crt" \
  -subj "/CN=ACCMIS Development Vault Client CA" >/dev/null 2>&1

openssl req -newkey rsa:3072 -nodes -sha256 \
  -keyout "$CLIENT_DIR/client.key" -out "$WORK_DIR/client.csr" \
  -subj "/CN=accmis-core-go" >/dev/null 2>&1

cat >"$WORK_DIR/client.ext" <<'EOF'
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth
EOF

openssl x509 -req -sha256 -days "$DAYS" \
  -in "$WORK_DIR/client.csr" \
  -CA "$CLIENT_DIR/client-ca.crt" -CAkey "$WORK_DIR/client-ca.key" -CAcreateserial \
  -extfile "$WORK_DIR/client.ext" -out "$CLIENT_DIR/client.crt" >/dev/null 2>&1

# The vault verifies callers against client-ca.crt in its own directory.
cp "$CLIENT_DIR/client-ca.crt" "$SERVER_DIR/client-ca.crt"
# The Go control plane verifies the vault against server-ca.crt in its directory.
cp "$SERVER_DIR/server-ca.crt" "$CLIENT_DIR/server-ca.crt"

# Development-only: distroless nonroot containers must be able to read these.
chmod 644 "$SERVER_DIR"/*.crt "$SERVER_DIR"/server.key "$CLIENT_DIR"/*.crt "$CLIENT_DIR"/client.key

echo "==> Wrote development TLS material:"
echo "    $SERVER_DIR/server.crt (SAN: crypto-vault-rust, localhost, 127.0.0.1)"
echo "    $SERVER_DIR/server.key"
echo "    $SERVER_DIR/client-ca.crt"
echo "    $CLIENT_DIR/client.crt"
echo "    $CLIENT_DIR/client.key"
echo "    $CLIENT_DIR/server-ca.crt"
