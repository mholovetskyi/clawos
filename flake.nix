{
  description = "ClawOS — An immutable, AI-native Linux OS where autonomous agents run in Firecracker microVMs";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    microvm = {
      url = "github:astro/microvm.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs = { self, nixpkgs, microvm }:
    let
      system = "x86_64-linux";

      pkgs = import nixpkgs {
        inherit system;
        overlays = [ self.overlays.default ];
      };
    in
    {
      # ── Package overlay ───────────────────────────────────────────────────
      overlays.default = import ./nix/overlays/default.nix;

      # ── Standalone packages ───────────────────────────────────────────────
      packages.${system} = {
        # Phase 1
        openclaw        = pkgs.callPackage ./nix/packages/openclaw.nix { };
        clawos-cli      = pkgs.callPackage ./nix/packages/clawos-cli.nix { };
        vm-launcher     = pkgs.callPackage ./nix/packages/vm-launcher.nix { };
        monitor-daemon  = pkgs.callPackage ./nix/packages/monitor-daemon.nix { };
        # The agent VM kernel (vmlinux format required by Firecracker)
        agent-vm-kernel = self.nixosConfigurations.clawos-agent-vm.config.system.build.kernel;

        # Phase 2 — exposed so `nix build .#<pkg>` works from the flake root
        clawos-orchestrator     = pkgs.callPackage ./nix/packages/orchestrator.nix { };
        clawos-identity-manager = pkgs.callPackage ./nix/packages/identity-manager.nix { };
        clawos-control-plane    = pkgs.callPackage ./nix/packages/control-plane.nix { };
        clawos-skill-web-search = pkgs.callPackage ./nix/packages/skill-web-search.nix { };

        # Phase 3
        inference-proxy = pkgs.callPackage ./nix/packages/inference-proxy.nix { };

        default = self.packages.${system}.clawos-cli;
      };

      # ── NixOS system configurations ───────────────────────────────────────
      nixosConfigurations = {

        # The ClawOS host machine (runs Firecracker, eBPF monitor, CLI)
        clawos-host = nixpkgs.lib.nixosSystem {
          inherit system;
          specialArgs = { inherit self microvm; };
          modules = [
            { nixpkgs.overlays = [ self.overlays.default ]; }
            microvm.nixosModules.host
            ./nix/hosts/host.nix
          ];
        };

        # The microVM guest OS (runs inside each Firecracker VM, runs openclaw-gateway)
        clawos-agent-vm = nixpkgs.lib.nixosSystem {
          inherit system;
          specialArgs = { inherit self microvm; };
          modules = [
            { nixpkgs.overlays = [ self.overlays.default ]; }
            microvm.nixosModules.microvm
            ./nix/hosts/agent-vm.nix
          ];
        };
      };

      # ── Development shell ─────────────────────────────────────────────────
      devShells.${system}.default = pkgs.mkShell {
        name = "clawos-dev";
        packages = with pkgs; [
          # Go toolchain (cli/ and vm/)
          go_1_22
          gopls
          # eBPF toolchain (observability/)
          clang
          llvm
          bpftool
          libbpf
          # Node.js (openclaw packaging)
          nodejs_22
          pnpm
          # Utilities
          jq
          curl
          git
          firecracker
          cryptsetup  # for veritysetup
        ];
        shellHook = ''
          echo "ClawOS development environment"
          echo "  make build-go    — build clawos-cli and vm-launcher"
          echo "  make monitor     — build eBPF monitor"
          echo "  make build-image — build agent VM NixOS image"
          echo "  make test-unit   — run Go unit tests"
        '';
      };
    };
}
