{ config, lib, pkgs, ... }:

let cfg = config.services.clawos-control-plane;
in {
  options.services.clawos-control-plane = {
    enable = lib.mkEnableOption "ClawOS control plane web UI";

    listenAddr = lib.mkOption {
      type    = lib.types.str;
      default = ":8080";
      description = "HTTP listen address.";
    };

    launcherURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://localhost:2080";
      description = "vm-launcher base URL.";
    };

    orchestratorURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://localhost:2081";
      description = "Orchestrator base URL.";
    };

    identityURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://localhost:2082";
      description = "Identity manager base URL.";
    };

    ebpfLogDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/log/clawos/ebpf";
      description = "Directory containing eBPF JSONL audit logs.";
    };

    skillRegistryDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/skills";
      description = "Skill registry directory (skill subdirs with manifest.json).";
    };

    package = lib.mkOption {
      type    = lib.types.package;
      default = pkgs.clawos-control-plane;
      description = "The control-plane package to use.";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.clawos-control-plane = {
      description = "ClawOS Control Plane";
      wantedBy    = [ "multi-user.target" ];
      after       = [
        "network.target"
        "clawos-vm-launcher.service"
        "clawos-orchestrator.service"
        "clawos-identity.service"
      ];

      environment = {
        CLAWOS_CONTROLPLANE_ADDR  = cfg.listenAddr;
        CLAWOS_LAUNCHER_URL       = cfg.launcherURL;
        CLAWOS_ORCHESTRATOR_URL   = cfg.orchestratorURL;
        CLAWOS_IDENTITY_URL       = cfg.identityURL;
        CLAWOS_EBPF_LOG_DIR       = cfg.ebpfLogDir;
        CLAWOS_SKILL_REGISTRY_DIR = cfg.skillRegistryDir;
      };

      serviceConfig = {
        ExecStart       = "${cfg.package}/bin/controlplane";
        Restart         = "on-failure";
        RestartSec      = "3s";
        DynamicUser     = true;
        StateDirectory  = "clawos";
        RuntimeDirectory = "clawos-controlplane";
        NoNewPrivileges = true;
        ProtectSystem   = "strict";
        ProtectHome     = true;
        PrivateTmp      = true;
        ReadPaths       = [ cfg.ebpfLogDir cfg.skillRegistryDir "/var/lib/clawos/static" ];
      };
    };

    # Open control plane port on all interfaces for browser access
    networking.firewall.allowedTCPPorts = [ 8080 ];
  };
}
