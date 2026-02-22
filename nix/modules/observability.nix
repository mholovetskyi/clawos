# ClawOS observability module — eBPF syscall monitor on the HOST.
# Deploys monitor-daemon as a systemd service. The daemon loads the eBPF
# program into the kernel, watches Firecracker process PIDs, and emits
# structured JSON audit events.
{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-observability;
in
{
  # ── Options ───────────────────────────────────────────────────────────────
  options.services.clawos-observability = {
    enable = lib.mkEnableOption "ClawOS eBPF syscall monitor";

    outputDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/log/clawos/ebpf";
      description = "Directory for JSONL audit event files.";
    };

    socketPath = lib.mkOption {
      type    = lib.types.path;
      default = "/run/clawos/monitor.sock";
      description = "Unix socket for real-time event streaming (Phase 2).";
    };

    launcherURL = lib.mkOption {
      type    = lib.types.str;
      default = "http://localhost:2080";
      description = "URL of the vm-launcher daemon (for PID sync).";
    };

    bpfObjectPath = lib.mkOption {
      type    = lib.types.path;
      default = "${pkgs.monitor-daemon}/lib/bpf/syscall-monitor.bpf.o";
      description = "Path to the compiled eBPF object file.";
    };
  };

  # ── Implementation ────────────────────────────────────────────────────────
  config = lib.mkIf cfg.enable {

    # Ensure BTF-enabled kernel is used (set in base.nix)
    # bpftool for debugging
    environment.systemPackages = with pkgs; [ bpftool bpftrace ];

    systemd.services.clawos-monitor = {
      description = "ClawOS eBPF Syscall Monitor";
      documentation = [ "https://github.com/clawos/clawos" ];

      # Start after vm-launcher so PID sync works on first poll
      after    = [ "local-fs.target" "clawos-vm-launcher.service" ];
      wants    = [ "clawos-vm-launcher.service" ];
      wantedBy = [ "multi-user.target" ];

      environment = {
        CLAWOS_BPF_OBJECT   = toString cfg.bpfObjectPath;
        CLAWOS_OUTPUT_DIR   = cfg.outputDir;
        CLAWOS_MONITOR_SOCK = cfg.socketPath;
        CLAWOS_LAUNCHER_URL = cfg.launcherURL;
      };

      serviceConfig = {
        Type            = "simple";
        # BPF program loading requires root (CAP_BPF or root)
        User            = "root";
        ExecStart       = "${pkgs.monitor-daemon}/bin/monitor-daemon";
        Restart         = "on-failure";
        RestartSec      = 5;

        # Runtime and log directories
        RuntimeDirectory = "clawos";
        LogsDirectory    = "clawos/ebpf";

        # Capabilities required for BPF
        AmbientCapabilities   = [ "CAP_BPF" "CAP_PERFMON" "CAP_SYS_RESOURCE" ];
        CapabilityBoundingSet = [ "CAP_BPF" "CAP_PERFMON" "CAP_SYS_RESOURCE" ];

        # Minimal hardening compatible with BPF loading
        NoNewPrivileges = false;  # must be false when using AmbientCapabilities
        ProtectSystem   = "strict";
        ReadWritePaths  = [ cfg.outputDir "/run/clawos" "/sys/kernel/btf" ];
        # BPF requires access to /proc and /sys
        ProtectProc     = "invisible";
      };
    };

    # Ensure output directory exists
    systemd.tmpfiles.rules = [
      "d ${cfg.outputDir} 0750 root root -"
    ];
  };
}
