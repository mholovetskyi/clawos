{ config, lib, pkgs, ... }:

let cfg = config.services.clawos-orchestrator;
in {
  options.services.clawos-orchestrator = {
    enable = lib.mkEnableOption "ClawOS multi-agent orchestrator";

    listenAddr = lib.mkOption {
      type    = lib.types.str;
      default = ":2081";
      description = "HTTP API listen address.";
    };

    dbPath = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/orchestrator.db";
      description = "Path to the SQLite state database.";
    };

    launcherURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://localhost:2080";
      description = "vm-launcher base URL for resolving gateway IPs.";
    };

    package = lib.mkOption {
      type    = lib.types.package;
      default = pkgs.clawos-orchestrator;
      description = "The orchestrator package to use.";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.clawos-orchestrator = {
      description = "ClawOS Multi-Agent Orchestrator";
      wantedBy    = [ "multi-user.target" ];
      after       = [ "network.target" "clawos-vm-launcher.service" ];

      environment = {
        CLAWOS_ORCHESTRATOR_ADDR = cfg.listenAddr;
        CLAWOS_ORCHESTRATOR_DB   = cfg.dbPath;
        CLAWOS_LAUNCHER_URL      = cfg.launcherURL;
      };

      serviceConfig = {
        ExecStart       = "${cfg.package}/bin/orchestrator";
        Restart         = "on-failure";
        RestartSec      = "3s";
        DynamicUser     = true;
        StateDirectory  = "clawos";
        RuntimeDirectory = "clawos-orchestrator";

        # Capabilities needed for vsock AF_VSOCK socket
        AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];

        # Hardening
        NoNewPrivileges       = true;
        ProtectSystem         = "strict";
        ProtectHome           = true;
        PrivateTmp            = true;
        ReadWritePaths        = [ "/var/lib/clawos" ];
      };
    };

    # Open orchestrator port on the loopback/host-only interface only.
    # The orchestrator is internal; do not expose on WAN.
    networking.firewall.extraCommands = lib.mkAfter ''
      iptables -A INPUT -i lo -p tcp --dport 2081 -j ACCEPT
    '';
  };
}
