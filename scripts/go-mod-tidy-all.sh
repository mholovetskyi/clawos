#!/usr/bin/env bash
# Run `go mod tidy` for every Go module in the ClawOS repository.
# Must be run inside the NixOS-WSL devShell (or any environment with Go 1.22+).
#
# Usage:
#   nix develop .#default --command bash scripts/go-mod-tidy-all.sh
#   # or, if Go is on PATH:
#   bash scripts/go-mod-tidy-all.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[tidy]${NC} $*"; }
warn()  { echo -e "${YELLOW}[warn]${NC} $*"; }
fail()  { echo -e "${RED}[FAIL]${NC} $*"; exit 1; }

command -v go &>/dev/null || fail "go not found — run inside: nix develop .#default"

# All Go modules in dependency order (no inter-module deps, so order doesn't matter)
MODULES=(
    vm
    cli
    orchestrator
    identity
    controlplane
    inference-proxy
    skills/web-search
    test
)

for mod in "${MODULES[@]}"; do
    dir="$ROOT_DIR/$mod"
    if [ ! -f "$dir/go.mod" ]; then
        warn "Skipping $mod (no go.mod found)"
        continue
    fi
    info "go mod tidy — $mod/"
    (cd "$dir" && go mod tidy)
    info "Done: $mod/"
done

info "All modules tidied."
echo ""
echo "Don't forget to commit the updated go.sum files:"
echo "  git add */go.sum skills/*/go.sum test/go.sum"
echo "  git commit -m 'chore: go mod tidy all modules'"
