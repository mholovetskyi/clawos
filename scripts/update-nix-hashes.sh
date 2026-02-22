#!/usr/bin/env bash
# Replace lib.fakeHash with real vendorHash values in all ClawOS Nix packages.
#
# How it works:
#   1. Attempt `nix build .#<package>` — this fails because lib.fakeHash is wrong.
#   2. Nix prints the real expected hash in the error output ("got: sha256-...").
#   3. We update the .nix file's vendorHash line with the real hash.
#   4. Repeat until all packages build successfully.
#
# Must be run on NixOS (or Linux with Nix + flakes enabled):
#   bash scripts/update-nix-hashes.sh
#
# For WSL2: ensure `nix.settings.experimental-features = [ "nix-command" "flakes" ]`
# in your NixOS config before running.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[hash]${NC}  $*"; }
warn()  { echo -e "${YELLOW}[warn]${NC}  $*"; }
ok()    { echo -e "${GREEN}[ok]${NC}    $*"; }
fail()  { echo -e "${RED}[FAIL]${NC}  $*"; exit 1; }

command -v nix &>/dev/null || fail "nix not found"

# Map: flake output attr → .nix package file
declare -A PACKAGES=(
    ["vm-launcher"]="nix/packages/vm-launcher.nix"
    ["clawos-cli"]="nix/packages/clawos-cli.nix"
    ["monitor-daemon"]="nix/packages/monitor-daemon.nix"
    ["clawos-orchestrator"]="nix/packages/orchestrator.nix"
    ["clawos-identity-manager"]="nix/packages/identity-manager.nix"
    ["clawos-control-plane"]="nix/packages/control-plane.nix"
    ["clawos-skill-web-search"]="nix/packages/skill-web-search.nix"
    ["inference-proxy"]="nix/packages/inference-proxy.nix"
)

cd "$ROOT_DIR"

failures=0

for attr in "${!PACKAGES[@]}"; do
    nix_file="${PACKAGES[$attr]}"
    full_path="$ROOT_DIR/$nix_file"

    if [ ! -f "$full_path" ]; then
        warn "Skipping $attr — $nix_file not found"
        continue
    fi

    # Check if fakeHash is still present
    if ! grep -q 'lib\.fakeHash\|fakeHash' "$full_path"; then
        ok "$attr — already has a real hash, skipping"
        continue
    fi

    info "Building $attr to get real vendorHash..."

    # Attempt the build; capture stderr (where hash errors appear)
    build_err=$(nix build ".#$attr" 2>&1 || true)

    # Extract "got: sha256-..." from the error output
    real_hash=$(echo "$build_err" | grep -oP 'got:\s+\Ksha256-[A-Za-z0-9+/=]+' | head -1)

    if [ -z "$real_hash" ]; then
        # Try alternate format: "  got:     sha256-..."
        real_hash=$(echo "$build_err" | grep 'got:' | awk '{print $NF}' | head -1)
    fi

    if [ -z "$real_hash" ]; then
        warn "$attr — could not extract hash from build output:"
        echo "$build_err" | tail -20
        ((failures++)) || true
        continue
    fi

    info "$attr → $real_hash"

    # Replace lib.fakeHash with the real hash in the .nix file
    # Handles both `vendorHash = lib.fakeHash;` and `vendorHash = lib.fakeHash`
    sed -i "s|vendorHash = lib\.fakeHash;|vendorHash = \"$real_hash\";|g" "$full_path"
    sed -i "s|vendorHash = lib\.fakeHash$|vendorHash = \"$real_hash\"|g" "$full_path"

    # Verify the build now succeeds
    if nix build ".#$attr" 2>/dev/null; then
        ok "$attr — build succeeded with real hash"
    else
        warn "$attr — build still failing after hash update (check $nix_file)"
        ((failures++)) || true
    fi
done

echo ""
if [ "$failures" -eq 0 ]; then
    info "All Nix packages updated successfully."
    echo ""
    echo "Commit the updated .nix files:"
    echo "  git add nix/packages/"
    echo "  git commit -m 'nix: replace fakeHash with real vendorHash values'"
else
    warn "$failures package(s) failed — check output above."
    exit 1
fi
