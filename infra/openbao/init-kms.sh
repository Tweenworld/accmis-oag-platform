#!/usr/bin/env sh
# Local development only.
#
# docker-compose.yml starts OpenBao with the image default command
# (`server -dev`): state is in memory, the root token is the fixed value from
# BAO_DEV_ROOT_TOKEN_ID, and no persistent storage or auto-unseal is configured.
#
# The Rust vault therefore resolves its hybrid Ed25519 + ML-DSA-65 signing seeds
# from VAULT_MODE=development fixed development seeds (see
# services/crypto-vault-rust/src/keyring.rs). No production key material is
# created here, and nothing survives an OpenBao container recreation.
#
# Keep this script idempotent and side-effect free for the local stack. A real
# deployment provisions Transit keys, persistent storage and auto-unseal in a
# separate, audited bootstrap outside this repository.

set -eu

echo "WARNING: OpenBao is running in dev mode (in-memory, fixed root token)." >&2
echo "WARNING: Vault signing keys are development seeds, not OpenBao-managed keys." >&2
