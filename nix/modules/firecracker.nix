# ClawOS Firecracker module — VM runtime on the host.
# Sets up the Linux bridge network, deploys the vm-launcher daemon,
# and ensures KVM access is available for Firecracker.
{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-firecracker;
in
{
  # ── Options ───────────────────────────────────────────────────────────────
  options.services.clawos-firecracker = {
    enable = lib.mkEnableOption "ClawOS Firecracker VM runtime";

    vmStateDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/vms";
      description = "Directory for Firecracker socket files and VM state JSON.";
    };

    workspaceBase = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/workspaces";
      description = "Base directory for per-agent workspace disk images.";
    };

    bridgeName = lib.mkOption {
      type    = lib.types.str;
      default = "clawos-br0";
      description = "Linux bridge interface name for VM networking.";
    };

    bridgeIP = lib.mkOption {
      type    = lib.types.str;
      default = "10.0.0.1";
      description = "Host IP on the VM bridge (default gateway for VMs).";
    };

    launcherPort = lib.mkOption {
      type    = lib.types.port;
      default = 2080;
      description = "TCP port for the vm-launcher HTTP API.";
    };

    agentKernelPath = lib.mkOption {
      type    = lib.types.path;
      description = "Path to the agent VM kernel (vmlinux format for Firecracker).";
    };

    agentRootfsPath = lib.mkOption {
      type    = lib.types.path;
      description = "Path to the agent VM root filesystem image (ext4).";
    };

    agentRootHash = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "dm-verity root hash for the agent rootfs (empty disables verity).";
    };
  };

  # ── Implementation ────────────────────────────────────────────────────────
  config = lib.mkIf cfg.enable {

    # Service user for VM management (needs kvm group for /dev/kvm access)
    users.users.clawos-vms = {
      isSystemUser       = true;
      group              = "clawos-vms";
      description        = "ClawOS VM manager";
      extraGroups        = [ "kvm" ];
    };
    users.groups.clawos-vms = { };

    # ── Bridge network for VM tap interfaces ──────────────────────────────
    networking.bridges.${cfg.bridgeName}.interfaces = [];
    networking.interfaces.${cfg.bridgeName} = {
      ipv4.addresses = [{
        address      = cfg.bridgeIP;
        prefixLength = 24;
      }];
    };

    # NAT: VMs behind the bridge get outbound internet via the host
    networking.nat = {
      enable            = true;
      internalInterfaces = [ cfg.bridgeName ];
      # externalInterface is auto-detected from the default route; override if needed:
      # externalInterface = "eth0";
    };

    # ── vm-launcher systemd service ───────────────────────────────────────
    systemd.services.clawos-vm-launcher = {
      description = "ClawOS VM Launcher — Firecracker control daemon";
      documentation = [ "https://github.com/clawos/clawos" ];
      after    = [ "network-online.target" ];
      wants    = [ "network-online.target" ];
      wantedBy = [ "multi-user.target" ];

      environment = {
        CLAWOS_VM_STATE_DIR    = cfg.vmStateDir;
        CLAWOS_WORKSPACE_BASE  = cfg.workspaceBase;
        CLAWOS_LAUNCHER_PORT   = toString cfg.launcherPort;
        CLAWOS_BRIDGE          = cfg.bridgeName;
        CLAWOS_BRIDGE_IP       = cfg.bridgeIP;
        CLAWOS_AGENT_KERNEL    = toString cfg.agentKernelPath;
        CLAWOS_AGENT_ROOTFS    = toString cfg.agentRootfsPath;
        CLAWOS_AGENT_ROOTHASH  = cfg.agentRootHash;
        # Firecracker binary location
        FIRECRACKER_BIN        = "${pkgs.firecracker}/bin/firecracker";
      };

      serviceConfig = {
        Type              = "simple";
        User              = "clawos-vms";
        Group             = "clawos-vms";
        ExecStart         = "${pkgs.vm-launcher}/bin/vm-launcher";
        Restart           = "on-failure";
        RestartSec        = 3;
        TimeoutStartSec   = 30;

        # Capabilities for tap device management
        AmbientCapabilities  = [ "CAP_NET_ADMIN" ];
        CapabilityBoundingSet = [ "CAP_NET_ADMIN" ];

        # State and runtime directories (systemd creates these)
        StateDirectory    = "clawos/vms clawos/workspaces";
        RuntimeDirectory  = "clawos";

        # Hardening
        NoNewPrivileges       = true;
        PrivateTmp            = true;
        ProtectSystem         = "strict";
        ProtectHome           = true;
        ReadWritePaths        = [ cfg.vmStateDir cfg.workspaceBase "/run/clawos" "/dev/kvm" ];
        RestrictAddressFamilies = [ "AF_INET" "AF_UNIX" ];
        SystemCallArchitectures = "native";
        # vm-launcher must be able to fork Firecracker processes
        RestrictNamespaces    = false;
      };
    };

    # ── State directories via tmpfiles ────────────────────────────────────
    systemd.tmpfiles.rules = [
      "d ${cfg.vmStateDir}   0750 clawos-vms clawos-vms -"
      "d ${cfg.workspaceBase} 0750 clawos-vms clawos-vms -"
    ];
  };
}
