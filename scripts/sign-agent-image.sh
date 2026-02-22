#!/usr/bin/env bash
# ClawOS agent image signing — Phase 3 chain-of-trust.
#
# Signs the kernel and rootfs root hash with an Ed25519 key so vm-launcher
# can verify image integrity before booting any Firecracker VM.
#
# Outputs:
#   result/signing-key.pub   — Ed25519 public key (hex; embed in vm-launcher config)
#   result/vmlinux.sig       — Ed25519 signature over SHA-256(vmlinux)
#   result/roothash.sig      — Ed25519 signature over the dm-verity root hash string
#
# The private key is kept in result/signing-key (chmod 600, never committed).
# In production, replace this with a hardware security module (HSM) or Vault.
#
# Usage:
#   # Generate keys + sign (first time or after image rebuild):
#   bash scripts/sign-agent-image.sh
#
#   # Sign with an existing key (key must be at result/signing-key):
#   CLAWOS_SIGN_KEY=result/signing-key bash scripts/sign-agent-image.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
RESULT_DIR="$ROOT_DIR/result"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[sign]${NC} $*"; }
warn()  { echo -e "${YELLOW}[warn]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*"; exit 1; }

command -v openssl &>/dev/null || error "openssl not found"

SIGN_KEY="${CLAWOS_SIGN_KEY:-$RESULT_DIR/signing-key}"
SIGN_PUB="$RESULT_DIR/signing-key.pub"

mkdir -p "$RESULT_DIR"

# ── 1. Generate Ed25519 key pair (if not already present) ───────────────────
if [ ! -f "$SIGN_KEY" ]; then
    info "Generating Ed25519 signing key pair..."
    openssl genpkey -algorithm ed25519 -out "$SIGN_KEY"
    chmod 600 "$SIGN_KEY"
    openssl pkey -in "$SIGN_KEY" -pubout -out "${SIGN_KEY}.pub.pem"
    # Export raw hex public key for embedding in vm-launcher config
    openssl pkey -in "$SIGN_KEY" -pubout -outform DER 2>/dev/null \
        | tail -c 32 | xxd -p -c 64 > "$SIGN_PUB"
    info "Key pair generated:"
    info "  Private: $SIGN_KEY  (keep secret, never commit)"
    info "  Public:  $SIGN_PUB  (embed as CLAWOS_SIGNING_PUBKEY)"
else
    info "Using existing signing key: $SIGN_KEY"
fi

# ── 2. Sign the kernel (vmlinux) ─────────────────────────────────────────────
KERNEL="$RESULT_DIR/vmlinux"
if [ -f "$KERNEL" ]; then
    info "Signing kernel: $KERNEL"
    # Ed25519 signs the raw file bytes — no external pre-hashing (pkeyutl -rawin).
    # Using `openssl dgst -sha256 -sign` would pre-hash, which breaks Ed25519
    # compatibility with Go's ed25519.Verify (which also takes the raw message).
    openssl pkeyutl -sign -rawin \
        -inkey "$SIGN_KEY" -in "$KERNEL" -out "$KERNEL.sig"
    # Verify immediately (also raw — no pre-hashing)
    openssl pkeyutl -verify -rawin \
        -pubin -inkey "${SIGN_KEY}.pub.pem" \
        -in "$KERNEL" -sigfile "$KERNEL.sig" &>/dev/null \
        && info "Kernel signature verified OK" \
        || error "Kernel signature verification failed!"
else
    warn "Kernel not found at $KERNEL — run build-agent-image.sh first"
fi

# ── 3. Sign the rootfs dm-verity root hash ────────────────────────────────────
ROOTHASH_FILE="$RESULT_DIR/roothash.txt"
if [ -f "$ROOTHASH_FILE" ]; then
    info "Signing rootfs hash: $ROOTHASH_FILE"
    # Sign the literal root hash file bytes (Ed25519 raw — no pre-hashing).
    openssl pkeyutl -sign -rawin \
        -inkey "$SIGN_KEY" -in "$ROOTHASH_FILE" -out "$ROOTHASH_FILE.sig"
    openssl pkeyutl -verify -rawin \
        -pubin -inkey "${SIGN_KEY}.pub.pem" \
        -in "$ROOTHASH_FILE" -sigfile "$ROOTHASH_FILE.sig" &>/dev/null \
        && info "Root hash signature verified OK" \
        || error "Root hash signature verification failed!"
else
    warn "roothash.txt not found — dm-verity hash not signed"
fi

# ── 4. Print environment variable export commands ────────────────────────────
PUBKEY=$(cat "$SIGN_PUB" 2>/dev/null || echo "")
echo ""
info "Signing complete. Export these for vm-launcher:"
echo ""
if [ -n "$PUBKEY" ]; then
    echo "  export CLAWOS_SIGNING_PUBKEY=$PUBKEY"
fi
if [ -f "$KERNEL.sig" ]; then
    echo "  export CLAWOS_KERNEL_SIG=$KERNEL.sig"
fi
if [ -f "$ROOTHASH_FILE.sig" ]; then
    echo "  export CLAWOS_ROOTHASH_SIG=$ROOTHASH_FILE.sig"
fi
echo ""
warn "Never commit result/signing-key — add to .gitignore"
