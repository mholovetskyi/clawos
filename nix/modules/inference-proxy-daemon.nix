# ClawOS inference-proxy daemon — Phase 3.
#
# Manages the Go inference-proxy process that sits between agent VMs and LLM
# backends. Distinct from inference-proxy.nix (which manages Ollama itself).
#
# Routing:
#   /api/* → Ollama (local, default: http://127.0.0.1:11434)
#   /v1/*  → Anthropic API (cloud, default: https://api.anthropic.com)
#
# Features: per-agent Ed25519-based rate limiting, SQLite token usage
# tracking, JSONL audit log, and X-Clawos-Agent header enforcement.
{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-inference-proxy-daemon;
in {
  options.services.clawos-inference-proxy-daemon = {
    enable = lib.mkEnableOption "ClawOS inference proxy daemon (LLM rate limiter + usage tracker)";

    listenAddr = lib.mkOption {
      type    = lib.types.str;
      default = "10.0.0.1:11435";
      description = ''
        Listen address on the VM bridge. Agent VMs talk to this endpoint.
        Default binds only on the internal bridge (10.0.0.1) — never expose
        this port on the WAN interface.
      '';
    };

    ollamaURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://127.0.0.1:11434";
      description = "Ollama backend URL. /api/* requests are forwarded here.";
    };

    anthropicURL = lib.mkOption {
      type    = lib.types.str;
      default = "https://api.anthropic.com";
      description = "Anthropic API base URL. /v1/* requests are forwarded here.";
    };

    dbPath = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/proxy.db";
      description = "SQLite database for per-agent token usage tracking.";
    };

    rateLimitRPM = lib.mkOption {
      type    = lib.types.int;
      default = 60;
      description = "Per-agent requests-per-minute rate limit (token-bucket).";
    };

    auditLogDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/log/clawos/ebpf";
      description = ''
        Directory where proxy-audit.jsonl is written.
        Shared with the eBPF monitor log directory for unified log ingestion.
      '';
    };

    bridgeInterface = lib.mkOption {
      type    = lib.types.str;
      default = "clawos-br0";
      description = "VM bridge interface name (used to scope firewall rules).";
    };

    package = lib.mkOption {
      type    = lib.types.package;
      default = pkgs.clawos-inference-proxy;
      description = "The inference-proxy Go binary package.";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.clawos-inference-proxy-daemon = {
      description = "ClawOS Inference Proxy Daemon";
      wantedBy    = [ "multi-user.target" ];
      after       = [ "network.target" ];

      environment = {
        CLAWOS_PROXY_ADDR           = cfg.listenAddr;
        CLAWOS_OLLAMA_URL           = cfg.ollamaURL;
        CLAWOS_ANTHROPIC_URL        = cfg.anthropicURL;
        CLAWOS_PROXY_DB             = cfg.dbPath;
        CLAWOS_PROXY_RATE_LIMIT_RPM = toString cfg.rateLimitRPM;
        CLAWOS_OUTPUT_DIR           = cfg.auditLogDir;
      };

      serviceConfig = {
        ExecStart      = "${cfg.package}/bin/inference-proxy";
        Restart        = "on-failure";
        RestartSec     = "3s";
        DynamicUser    = true;
        StateDirectory = "clawos";
        LogsDirectory  = "clawos/ebpf";

        # Ensure the database and audit log directories are writable.
        ReadWritePaths = [
          "/var/lib/clawos"
          "/var/log/clawos/ebpf"
        ];

        # Hardening
        NoNewPrivileges       = true;
        ProtectSystem         = "strict";
        ProtectHome           = true;
        PrivateTmp            = true;
        CapabilityBoundingSet = "";   # no capabilities needed
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
        RestrictNamespaces    = true;
        LockPersonality       = true;
        MemoryDenyWriteExecute = true;
      };
    };

    # Firewall: allow agents on the bridge to reach the proxy port.
    # Do NOT open 11435 globally — only on the bridge interface.
    networking.firewall.interfaces.${cfg.bridgeInterface} = {
      allowedTCPPorts = [ 11435 ];
    };
  };
}
