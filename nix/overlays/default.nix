# Package overlay — adds ClawOS-specific packages to nixpkgs.
# All modules can reference these by name (e.g. pkgs.openclaw, pkgs.clawos-cli).
final: prev: {
  openclaw       = final.callPackage ../packages/openclaw.nix { };
  clawos-cli     = final.callPackage ../packages/clawos-cli.nix { };
  vm-launcher    = final.callPackage ../packages/vm-launcher.nix { };
  monitor-daemon = final.callPackage ../packages/monitor-daemon.nix { };

  # Phase 2
  clawos-orchestrator     = final.callPackage ../packages/orchestrator.nix { };
  clawos-identity-manager = final.callPackage ../packages/identity-manager.nix { };
  clawos-control-plane    = final.callPackage ../packages/control-plane.nix { };
  clawos-skill-web-search = final.callPackage ../packages/skill-web-search.nix { };

  # Phase 3
  clawos-inference-proxy  = final.callPackage ../packages/inference-proxy.nix { };
}
