#!/usr/bin/env bash
# dev-redis.sh — podman helpers for Keyline development and integration
# tests (ADR 0006). Starts Redis 8 (primary), Valkey 8 (secondary), an
# auth-required Redis, and a TLS-only Redis with a self-signed certificate.
#
#   scripts/dev-redis.sh up      start all four containers
#   scripts/dev-redis.sh down    stop and remove them (keys are ephemeral)
#   scripts/dev-redis.sh status  show container states
#   scripts/dev-redis.sh clean   down + remove the generated certificates
#
# After `up`, the integration suite runs with:
#   KEYLINE_INTEGRATION=1 \
#   KEYLINE_AUTH_ADDR=127.0.0.1:6391 KEYLINE_AUTH_PASSWORD=keyline-secret \
#   KEYLINE_TLS_ADDR=127.0.0.1:6390 \
#   go test ./internal/redisdb -run Integration
#
# Addresses: Redis 127.0.0.1:6379, Valkey 127.0.0.1:6380, auth 6391, TLS 6390.
set -euo pipefail

REDIS_IMAGE="docker.io/library/redis:8"
VALKEY_IMAGE="docker.io/valkey/valkey:8"
AUTH_PASSWORD="keyline-secret"

CERT_DIR="$(cd "$(dirname "$0")/.." && pwd)/.certs"
NETWORK="keyline-dev"

c_exists() { podman container exists "$1" 2>/dev/null; }

c_rm() {
  if c_exists "$1"; then
    podman rm -f "$1" >/dev/null
  fi
}

gen_certs() {
  mkdir -p "$CERT_DIR"
  if [[ -f "$CERT_DIR/server.crt" && -f "$CERT_DIR/server.key" ]]; then
    return
  fi
  echo "Generating self-signed certificate for TLS (CN=localhost) in $CERT_DIR"
  openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
    -keyout "$CERT_DIR/server.key" -out "$CERT_DIR/server.crt" \
    -subj "/CN=localhost" \
    -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" >/dev/null 2>&1
  # OpenSSL 3/4 writes the key 0600; redis-server inside the container runs
  # as its own uid and cannot read it, so the server would exit at startup.
  chmod 644 "$CERT_DIR/server.key"
}

ensure_network() {
  if ! podman network exists "$NETWORK" 2>/dev/null; then
    podman network create "$NETWORK" >/dev/null
  fi
}

up() {
  ensure_network
  gen_certs

  c_rm keyline-redis
  c_rm keyline-valkey
  c_rm keyline-redis-auth
  c_rm keyline-redis-tls

  podman run -d --name keyline-redis --network "$NETWORK" \
    -p 127.0.0.1:6379:6379 "$REDIS_IMAGE" >/dev/null

  podman run -d --name keyline-valkey --network "$NETWORK" \
    -p 127.0.0.1:6380:6379 "$VALKEY_IMAGE" >/dev/null

  podman run -d --name keyline-redis-auth --network "$NETWORK" \
    -p 127.0.0.1:6391:6379 "$REDIS_IMAGE" \
    redis-server --requirepass "$AUTH_PASSWORD" >/dev/null

  podman run -d --name keyline-redis-tls --network "$NETWORK" \
    -p 127.0.0.1:6390:6379 \
    -v "$CERT_DIR":/tls:ro,Z \
    "$REDIS_IMAGE" \
    redis-server --port 0 --tls-port 6379 \
    --tls-cert-file /tls/server.crt --tls-key-file /tls/server.key \
    --tls-ca-cert-file /tls/server.crt \
    --tls-auth-clients no >/dev/null

  echo "Up. Redis :6379  Valkey :6380  auth :6391  TLS :6390"
  echo "Run integration tests with:"
  echo "  KEYLINE_INTEGRATION=1 KEYLINE_AUTH_ADDR=127.0.0.1:6391 \\"
  echo "  KEYLINE_AUTH_PASSWORD=$AUTH_PASSWORD KEYLINE_TLS_ADDR=127.0.0.1:6390 \\"
  echo "  go test ./internal/redisdb -run Integration"
}

down() {
  for c in keyline-redis keyline-valkey keyline-redis-auth keyline-redis-tls; do
    c_rm "$c"
  done
  echo "Down."
}

status() {
  podman ps -a --filter name=keyline- --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'
}

clean() {
  down
  if [[ -d "$CERT_DIR" ]]; then
    rm -rf "$CERT_DIR"
    echo "Removed $CERT_DIR"
  fi
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  status) status ;;
  clean) clean ;;
  *)
    echo "Usage: $0 up|down|status|clean" >&2
    exit 2
    ;;
esac
