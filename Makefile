# ClawOS Phase 1 + Phase 2 + Phase 3 Makefile
# Run `make help` to see all available targets.

SHELL       := bash
BIN_DIR     := bin
RESULT_DIR  := result

# Detect platform for binary extension
GOOS   ?= linux
GOARCH ?= amd64

.PHONY: help all build-go build-image monitor cli vm-launcher \
        orchestrator identity controlplane inference-proxy \
        test-unit test-integration test-phase2 test-phase3 \
        sign go-mod-tidy nix-hashes fmt clean

# ── Help ──────────────────────────────────────────────────────────────────────
help:
	@echo "ClawOS — Build Targets"
	@echo ""
	@echo "  Development (no Nix required):"
	@echo "    make build-go          — build all Go binaries (Phase 1 + Phase 2 + Phase 3)"
	@echo "    make cli               — build only the clawos CLI"
	@echo "    make vm-launcher       — build only the vm-launcher daemon"
	@echo "    make orchestrator      — build only the orchestrator daemon"
	@echo "    make identity          — build only the identity manager daemon"
	@echo "    make controlplane      — build only the control plane server"
	@echo "    make inference-proxy   — build only the inference proxy (Phase 3)"
	@echo "    make monitor           — compile eBPF program + monitor daemon (Linux + clang)"
	@echo "    make fmt               — gofmt all Go source files"
	@echo "    make test-unit         — run Go unit tests (cli/ and vm/)"
	@echo ""
	@echo "  NixOS builds (requires nix with flakes):"
	@echo "    make build-image       — build agent VM NixOS image + dm-verity hash"
	@echo "    make build-host        — build ClawOS host NixOS image"
	@echo "    make nix-shell         — enter the ClawOS development Nix shell"
	@echo ""
	@echo "  Integration tests (requires running ClawOS stack):"
	@echo "    make test-integration  — run Phase 1 PoC end-to-end test"
	@echo "    make test-phase2       — run Phase 2 enterprise end-to-end test"
	@echo "    make test-phase3       — run Phase 3 production end-to-end test"
	@echo ""
	@echo "  Phase 3 helpers (require NixOS-WSL or Linux with Go/Nix):"
	@echo "    make sign              — sign kernel + rootfs hash (scripts/sign-agent-image.sh)"
	@echo "    make go-mod-tidy       — run go mod tidy for all modules"
	@echo "    make nix-hashes        — replace lib.fakeHash with real vendorHash values"
	@echo ""
	@echo "  Housekeeping:"
	@echo "    make clean             — remove build artifacts"

# ── Default target ────────────────────────────────────────────────────────────
all: build-go

# ── Go binaries ───────────────────────────────────────────────────────────────
build-go: cli vm-launcher orchestrator identity controlplane inference-proxy

cli:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/clawos"
	@cd cli && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/clawos .

vm-launcher:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/vm-launcher"
	@cd vm && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/vm-launcher .

orchestrator:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/orchestrator"
	@cd orchestrator && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/orchestrator .

identity:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/identity-manager"
	@cd identity && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/identity-manager .

controlplane:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/control-plane"
	@cd controlplane && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/control-plane .

inference-proxy:
	@mkdir -p $(BIN_DIR)
	@echo "  BUILD  bin/inference-proxy"
	@cd inference-proxy && GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o ../$(BIN_DIR)/inference-proxy .

# ── eBPF + monitor daemon ─────────────────────────────────────────────────────
monitor:
	@echo "  BUILD  observability/syscall-monitor.bpf.o + monitor-daemon"
	@$(MAKE) -C observability/

# ── NixOS image builds ────────────────────────────────────────────────────────
build-image:
	@echo "  NIX BUILD  agent VM image"
	@bash scripts/build-agent-image.sh

build-host:
	@echo "  NIX BUILD  ClawOS host"
	@nix build .#nixosConfigurations.clawos-host.config.system.build.toplevel \
		--out-link $(RESULT_DIR)/clawos-host \
		--print-build-logs

nix-shell:
	@nix develop .#default

# ── Tests ─────────────────────────────────────────────────────────────────────
test-unit:
	@echo "  TEST  cli/"
	@cd cli && go test ./... -v -count=1
	@echo "  TEST  vm/"
	@cd vm  && go test ./... -v -count=1
	@echo "  TEST  test/ (unit-only: CEF/SIEM, rate limiter, audit log)"
	@cd test && go test -v -run 'TestCEF|TestProxy|TestRateLimiter|TestSIEM' -count=1 .

test-integration:
	@echo "  TEST  test/phase1-poc_test.go"
	@cd test && go test -v -run TestPhase1PoC -timeout 5m .

test-phase2:
	@echo "  TEST  test/phase2-enterprise_test.go"
	@cd test && go test -v -run TestPhase2Enterprise -timeout 10m .

test-phase3:
	@echo "  TEST  test/phase3-production_test.go"
	@cd test && go test -v -run TestPhase3Production -timeout 15m .

# ── Phase 3 helpers ───────────────────────────────────────────────────────────
sign:
	@echo "  SIGN  kernel + rootfs hash"
	@bash scripts/sign-agent-image.sh

go-mod-tidy:
	@echo "  TIDY  all Go modules"
	@bash scripts/go-mod-tidy-all.sh

nix-hashes:
	@echo "  HASH  update Nix vendorHash values"
	@bash scripts/update-nix-hashes.sh

# ── Formatting ────────────────────────────────────────────────────────────────
fmt:
	@gofmt -w cli/ vm/ orchestrator/ identity/ controlplane/ inference-proxy/

# ── Clean ─────────────────────────────────────────────────────────────────────
clean:
	@rm -rf $(BIN_DIR)/ $(RESULT_DIR)/
	@$(MAKE) -C observability/ clean 2>/dev/null || true
	@echo "  CLEAN  done"
