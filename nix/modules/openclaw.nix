# ClawOS openclaw-gateway module — runs INSIDE each Firecracker microVM.
# Adapted from openclawlinux/nix/modules/openclaw-gateway.nix for the microVM context.
{ config, lib, pkgs, ... }:

let
  cfg = config.services.openclaw-gateway;

  # Minimal default gateway config — agents configure themselves via workspace
  defaultConfig = pkgs.writeText "openclaw-default.json" (builtins.toJSON {
    gateway = {
      port = cfg.port;
      bind = "loopback";
      auth = { };
    };
  });
in
{
  # ── Options ───────────────────────────────────────────────────────────────
  options.services.openclaw-gateway = {
    enable = lib.mkEnableOption "OpenClaw Gateway daemon";

    port = lib.mkOption {
      type    = lib.types.port;
      default = 18789;
      description = "TCP port for the Gateway WebSocket + HTTP interface.";
    };

    stateDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/openclaw";
      description = "Directory for Gateway state, config, sessions, and workspace.";
    };

    workspaceDir = lib.mkOption {
      type    = lib.types.path;
      default = "/workspace";
      description = "Agent workspace directory (mounted from host block device /dev/vdc).";
    };

    configFile = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "Path to custom openclaw.json. If null, a minimal default is generated.";
    };

    package = lib.mkOption {
      type    = lib.types.package;
      default = pkgs.openclaw;
      description = "The OpenClaw package to use.";
    };
  };

  # ── Implementation ────────────────────────────────────────────────────────
  config = lib.mkIf cfg.enable {

    users.users.openclaw = {
      isSystemUser = true;
      group        = "openclaw";
      home         = cfg.stateDir;
      createHome   = true;
      description  = "OpenClaw Gateway service user";
    };
    users.groups.openclaw = { };

    systemd.services.openclaw-gateway = {
      description = "OpenClaw Gateway — AI agent control plane";
      documentation = [ "https://docs.openclaw.ai/gateway" ];

      after    = [ "network-online.target" "local-fs.target" ];
      wants    = [ "network-online.target" ];
      wantedBy = [ "multi-user.target" ];

      environment = {
        HOME                    = cfg.stateDir;
        NODE_ENV                = "production";
        OPENCLAW_GATEWAY_PORT   = toString cfg.port;
        # .env file in workspace is read by openclaw at startup (contains API keys)
        DOTENV_PATH             = "${cfg.workspaceDir}/.env";
      };

      serviceConfig = {
        Type              = "simple";
        User              = "openclaw";
        Group             = "openclaw";
        WorkingDirectory  = cfg.stateDir;
        ExecStart         = "${cfg.package}/bin/openclaw gateway run";
        Restart           = "on-failure";
        RestartSec        = 5;
        TimeoutStartSec   = 60;
        TimeoutStopSec    = 15;

        # systemd manages state dir lifecycle
        StateDirectory     = "openclaw";
        StateDirectoryMode = "0750";

        # Pre-start: seed config and set permissions (runs as root via + prefix)
        ExecStartPre = let
          preStart = pkgs.writeShellScript "openclaw-gateway-prestart" ''
            set -euo pipefail
            STATE="${cfg.stateDir}"
            WORKSPACE="${cfg.workspaceDir}"

            mkdir -p "$STATE/.openclaw"
            mkdir -p "$STATE/.openclaw/workspace"
            mkdir -p "$STATE/.openclaw/workspace/memory"

            # Seed config if not present
            if [ ! -f "$STATE/.openclaw/openclaw.json" ]; then
              cp ${if cfg.configFile != null then cfg.configFile else defaultConfig} \
                 "$STATE/.openclaw/openclaw.json"
              chmod 660 "$STATE/.openclaw/openclaw.json"
            fi

            # Copy .env from workspace volume if available (contains API keys)
            if [ -f "$WORKSPACE/.env" ] && [ ! -f "$STATE/.openclaw/.env" ]; then
              cp "$WORKSPACE/.env" "$STATE/.openclaw/.env"
              chmod 600 "$STATE/.openclaw/.env"
            fi

            chown -R openclaw:openclaw "$STATE"
          '';
        in "+${preStart}";

        # Sandboxing (lighter than host — Firecracker provides outer isolation)
        NoNewPrivileges         = true;
        PrivateTmp              = true;
        PrivateDevices          = true;
        ProtectSystem           = "strict";
        ProtectHome             = true;
        ReadWritePaths          = [ cfg.stateDir cfg.workspaceDir ];
        ProtectKernelTunables   = true;
        ProtectKernelModules    = true;
        ProtectControlGroups    = true;
        RestrictSUIDSGID        = true;
        RestrictNamespaces      = true;
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
        LockPersonality         = true;
        RemoveIPC               = true;
        # Node.js JIT requires this to be false
        MemoryDenyWriteExecute  = false;
        SystemCallArchitectures = "native";
        UMask                   = "0077";
      };
    };

    # State dir and workspace mount point via tmpfiles
    systemd.tmpfiles.rules = [
      "d ${cfg.stateDir}    0750 openclaw openclaw -"
      "d ${cfg.workspaceDir} 0755 openclaw openclaw -"
    ];

    # Open gateway port in the VM's internal firewall
    networking.firewall.allowedTCPPorts = lib.mkIf (cfg.port != 0) [ cfg.port ];
  };
}
