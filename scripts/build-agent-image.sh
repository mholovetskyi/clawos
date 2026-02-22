#!/usr/bin/env bash
# Build the ClawOS agent VM NixOS image and generate dm-verity root hash.
#
# Outputs:
#   result/agent-vm/    — symlink to Nix build result
#   result/vmlinux      — kernel (vmlinux format for Firecracker)
#   result/rootfs.img   — agent VM root filesystem (ext4)
#   result/hash.img     — dm-verity hash tree
#   result/roothash.txt — root hash string (set as CLAWOS_AGENT_ROOTHASH)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
RESULT_DIR="$ROOT_DIR/result"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*"; }

mkdir -p "$RESULT_DIR"

# ── 1. Build agent VM NixOS image via Nix ───────────────────────────────────
info "Building agent VM NixOS image..."
info "(This may take several minutes on first build — Nix is fetching and compiling packages)"

nix build \
    "$ROOT_DIR#nixosConfigurations.clawos-agent-vm.config.system.build.vm" \
    --out-link "$RESULT_DIR/agent-vm" \
    --print-build-logs

if [ ! -L "$RESULT_DIR/agent-vm" ]; then
    error "Nix build did not produce result/agent-vm"
    exit 1
fi

info "Agent VM image built: $RESULT_DIR/agent-vm"

# ── 2. Extract kernel and rootfs ─────────────────────────────────────────────
# microvm.nix produces different output paths depending on hypervisor.
# For Firecracker, look for the kernel and disk image.
KERNEL_SRC=$(find "$RESULT_DIR/agent-vm" -name "vmlinux" -o -name "bzImage" 2>/dev/null | head -1)
ROOTFS_SRC=$(find "$RESULT_DIR/agent-vm" -name "*.img" -o -name "rootfs" 2>/dev/null | head -1)

if [ -z "$KERNEL_SRC" ]; then
    # Try getting kernel from the NixOS configuration directly
    KERNEL_SRC=$(nix eval \
        --raw "$ROOT_DIR#nixosConfigurations.clawos-agent-vm.config.system.build.kernel" \
        2>/dev/null)/bzImage
fi

if [ -n "$KERNEL_SRC" ] && [ -f "$KERNEL_SRC" ]; then
    cp "$KERNEL_SRC" "$RESULT_DIR/vmlinux"
    info "Kernel: $RESULT_DIR/vmlinux"
else
    warn "Could not locate kernel image. Set CLAWOS_AGENT_KERNEL manually."
fi

if [ -n "$ROOTFS_SRC" ] && [ -f "$ROOTFS_SRC" ]; then
    cp "$ROOTFS_SRC" "$RESULT_DIR/rootfs.img"
    info "Rootfs: $RESULT_DIR/rootfs.img"
else
    warn "Could not locate rootfs image. Set CLAWOS_AGENT_ROOTFS manually."
fi

# ── 3. Generate dm-verity hash (if rootfs exists and cryptsetup is available) ──
if [ -f "$RESULT_DIR/rootfs.img" ] && command -v veritysetup &>/dev/null; then
    info "Generating dm-verity hash for rootfs..."

    # Make rootfs read-only before generating hash (required by veritysetup)
    ROOTFS_RO="$RESULT_DIR/rootfs-ro.img"
    cp "$RESULT_DIR/rootfs.img" "$ROOTFS_RO"

    VERITY_OUT=$(veritysetup format "$ROOTFS_RO" "$RESULT_DIR/hash.img" 2>&1)
    ROOT_HASH=$(echo "$VERITY_OUT" | grep "Root hash:" | awk '{print $3}')

    if [ -n "$ROOT_HASH" ]; then
        echo "$ROOT_HASH" > "$RESULT_DIR/roothash.txt"
        info "Root hash: $ROOT_HASH"
        info "Saved to: $RESULT_DIR/roothash.txt"
    else
        warn "Could not extract root hash from veritysetup output."
    fi
    rm -f "$ROOTFS_RO"
else
    if [ ! -f "$RESULT_DIR/rootfs.img" ]; then
        warn "Skipping dm-verity (rootfs not found)."
    else
        warn "Skipping dm-verity (veritysetup not available). Install cryptsetup."
    fi
fi

# ── 4. Print environment variable export commands ────────────────────────────
echo ""
info "Build complete. Export these variables for vm-launcher:"
echo ""
if [ -f "$RESULT_DIR/vmlinux" ]; then
    echo "  export CLAWOS_AGENT_KERNEL=$RESULT_DIR/vmlinux"
fi
if [ -f "$RESULT_DIR/rootfs.img" ]; then
    echo "  export CLAWOS_AGENT_ROOTFS=$RESULT_DIR/rootfs.img"
fi
if [ -f "$RESULT_DIR/roothash.txt" ]; then
    ROOT_HASH=$(cat "$RESULT_DIR/roothash.txt")
    echo "  export CLAWOS_AGENT_ROOTHASH=$ROOT_HASH"
fi
echo ""
echo "  Or run: source <(bash scripts/build-agent-image.sh 2>/dev/null | grep 'export')"
