#!/usr/bin/env bash
# Bootstraps the local stack after `docker compose up`: Keycloak's database,
# the application role password and the SeaweedFS WORM bucket. Safe to run twice.
#
# Usage: bash scripts/init-stack.sh
#   COMPOSE            override the compose command
#   APP_DB_PASSWORD    application role password (default: dev_app_rls_secret)
#   SEAWEED_WORM_BUCKET bucket name (default: accmis-sec106b-worm)
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

COMPOSE="${COMPOSE:-docker compose -f docker-compose.yml}"
APP_DB_PASSWORD="${APP_DB_PASSWORD:-dev_app_rls_secret}"
POSTGRES_SUPERUSER_PASSWORD="${POSTGRES_SUPERUSER_PASSWORD:-dev_sovereign_pg18_secret}"
SEAWEED_WORM_BUCKET="${SEAWEED_WORM_BUCKET:-accmis-sec106b-worm}"

pg() {
  $COMPOSE exec -T -e PGPASSWORD="$POSTGRES_SUPERUSER_PASSWORD" postgres \
    psql -U postgres -d accmis_sovereign -v ON_ERROR_STOP=1 "$@"
}

echo "==> Waiting for PostgreSQL readiness..."
for _ in $(seq 1 30); do
  if $COMPOSE exec -T postgres pg_isready -U postgres -d accmis_sovereign >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
$COMPOSE exec -T postgres pg_isready -U postgres -d accmis_sovereign >/dev/null

echo "==> Ensuring keycloak_iam database exists (idempotent)..."
if [ "$(pg -tAc "SELECT 1 FROM pg_database WHERE datname = 'keycloak_iam'")" = "1" ]; then
  echo "    keycloak_iam already exists."
else
  pg -c "CREATE DATABASE keycloak_iam;"
  echo "    keycloak_iam created."
fi

echo "==> Provisioning accmis_app_user password from APP_DB_PASSWORD..."
printf "%s\n" "ALTER ROLE accmis_app_user WITH PASSWORD :'app_pw';" |
  pg -v app_pw="$APP_DB_PASSWORD" >/dev/null
echo "    accmis_app_user password aligned."

# ---------------------------------------------------------------------------
# SeaweedFS WORM bucket.
#
# SeaweedFS 3.85 (the pinned image) does not implement the S3 Object Lock API:
# there is no object-lock/retention/legal-hold code path in the 3.85 S3 gateway.
# The bucket can therefore be created and used, but COMPLIANCE-mode retention
# cannot be enforced by this local image. Do not treat local dev storage as
# tamper-proof. The vault still content-addresses and hashes every object.
# ---------------------------------------------------------------------------
echo "==> Ensuring SeaweedFS bucket '$SEAWEED_WORM_BUCKET' exists (idempotent)..."
bucket_list() {
  printf 's3.bucket.list\n' | $COMPOSE exec -T seaweedfs \
    weed shell -master=127.0.0.1:9333 -filer=127.0.0.1:8888 2>/dev/null || true
}

for _ in $(seq 1 30); do
  if $COMPOSE exec -T seaweedfs wget -q -O /dev/null http://127.0.0.1:9333/cluster/status >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
$COMPOSE exec -T seaweedfs wget -q -O /dev/null http://127.0.0.1:9333/cluster/status >/dev/null

if bucket_list | grep -Eq "(^|[[:space:]])${SEAWEED_WORM_BUCKET}([[:space:]]|$)"; then
  echo "    Bucket already exists."
else
  printf 's3.bucket.create -name %s\n' "$SEAWEED_WORM_BUCKET" | $COMPOSE exec -T seaweedfs \
    weed shell -master=127.0.0.1:9333 -filer=127.0.0.1:8888 >/dev/null
  echo "    Bucket created."
fi

echo "WARNING: SeaweedFS 3.85 does not support S3 Object Lock or retention." >&2
echo "         The local WORM bucket is not immutable. Production must use an" >&2
echo "         object store that enforces Object Lock in COMPLIANCE mode." >&2

echo "WARNING: OpenBao runs with the image default 'server -dev': in-memory state," >&2
echo "         fixed root token, and keys lost on container recreation (R05/R30)." >&2

# ---------------------------------------------------------------------------
# Demo realm persona passwords (Slice 3a).
#
# The demo realm import creates synthetic users but no credentials. The password
# must come from the environment (DEMO_PERSONA_PASSWORD, at least 12 characters)
# and is set through the Keycloak Admin API from inside the container. Nothing is
# written to disk and nothing is committed. With no password set, the personas
# stay without credentials and /api/auth/demo-login answers 404.
# ---------------------------------------------------------------------------
DEMO_PERSONA_PASSWORD="${DEMO_PERSONA_PASSWORD:-}"
DEMO_REALM="${DEMO_REALM:-acc-demo}"
KEYCLOAK_ADMIN_PASSWORD="${KEYCLOAK_ADMIN_PASSWORD:-dev_kc_admin_secret}"

if [ "${#DEMO_PERSONA_PASSWORD}" -lt 12 ]; then
  echo "==> DEMO_PERSONA_PASSWORD is unset or shorter than 12; demo personas stay disabled." >&2
else
  echo "==> Provisioning demo persona passwords in realm '$DEMO_REALM'..."
  kc() { $COMPOSE exec -T keycloak /opt/keycloak/bin/kcadm.sh "$@"; }

  kc_ready=0
  for _ in $(seq 1 60); do
    if kc config credentials --server http://localhost:8080 --realm master \
      --user admin --password "$KEYCLOAK_ADMIN_PASSWORD" >/dev/null 2>&1; then
      kc_ready=1
      break
    fi
    sleep 2
  done

  if [ "$kc_ready" -ne 1 ]; then
    echo "    Keycloak admin endpoint did not become ready; personas not provisioned." >&2
  else
    for user in demo-clerk demo-advocate demo-counsel demo-mediator demo-supervisor; do
      if kc set-password -r "$DEMO_REALM" --username "$user" --new-password "$DEMO_PERSONA_PASSWORD" >/dev/null 2>&1; then
        echo "    $user: password set."
      else
        echo "    $user: set-password failed (is the demo realm imported?)." >&2
      fi
    done
  fi
fi

echo "==> Infrastructure bootstrap complete."
