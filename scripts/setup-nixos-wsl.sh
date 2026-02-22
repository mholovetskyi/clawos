#!/usr/bin/env bash
# ClawOS development environment setup for NixOS-WSL.
# Run this once after installing NixOS-WSL on Windows 11 WSL2.
set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()    { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()    { echo -e "${YELLOW}[WARN]${NC} $*"; }
error()   { echo -e "${RED}[ERROR]${NC} $*"; }

# ── 1. Verify NixOS ──────────────────────────────────────────────────────────
if ! command -v nixos-version &>/dev/null; then
    error "This script must run on NixOS (NixOS-WSL)."
    error "Install from: https://github.com/nix-community/NixOS-WSL"
    exit 1
fi
info "NixOS version: $(nixos-version)"

# ── 2. Enable Nix flakes ─────────────────────────────────────────────────────
NIX_CONF="/etc/nix/nix.conf"
if ! grep -q "flakes" "$NIX_CONF" 2>/dev/null; then
    info "Enabling Nix flakes in $NIX_CONF ..."
    echo "experimental-features = nix-command flakes" | sudo tee -a "$NIX_CONF"
else
    info "Nix flakes already enabled."
fi

# ── 3. Install development tools ─────────────────────────────────────────────
info "Installing development tools..."
nix-env -iA \
    nixpkgs.git \
    nixpkgs.go_1_22 \
    nixpkgs.clang \
    nixpkgs.llvm \
    nixpkgs.bpftool \
    nixpkgs.libbpf \
    nixpkgs.nodejs_22 \
    nixpkgs.pnpm \
    nixpkgs.jq \
    nixpkgs.curl \
    nixpkgs.cryptsetup \
    nixpkgs.firecracker \
    nixpkgs.iproute2

# ── 4. WSL2 + KVM check ──────────────────────────────────────────────────────
info "Checking KVM availability..."
if [ -e /dev/kvm ]; then
    info "/dev/kvm is available — Firecracker will work."
else
    warn "/dev/kvm NOT found. Firecracker requires KVM."
    warn ""
    warn "To enable nested virtualization on Windows 11:"
    warn "  1. Edit (or create) %USERPROFILE%\\.wslconfig:"
    warn "       [wsl2]"
    warn "       nestedVirtualization=true"
    warn "  2. Run: wsl --shutdown"
    warn "  3. Restart WSL: wsl"
    warn ""
    warn "Also ensure Hyper-V is enabled in Windows Features."
fi

# ── 5. Check Windows filesystem access ───────────────────────────────────────
if [ -d /mnt/c/Projects/clawos ]; then
    info "ClawOS project detected at /mnt/c/Projects/clawos (via Windows filesystem)"
    info "You can work from /mnt/c/Projects/clawos/clawos"
else
    warn "ClawOS project not found at /mnt/c/Projects/clawos"
    warn "Ensure your Windows project directory is accessible via WSL2."
fi

# ── 6. Final summary ─────────────────────────────────────────────────────────
echo ""
info "Setup complete!"
echo ""
echo "  Next steps:"
echo "  1. cd /mnt/c/Projects/clawos/clawos"
echo "  2. nix develop                  # enter dev shell"
echo "  3. make build-go                # build CLI and vm-launcher"
echo "  4. make build-image             # build agent VM image (requires KVM)"
echo "  5. clawos status                # verify system is ready"
echo ""
echo "  Full documentation: README.md"
