# ClawOS agent VM — NixOS configuration for each Firecracker microVM guest.
# Runs OpenClaw gateway as the sole service. Minimal, fast-booting.
# One instance of this configuration runs per agent.
{ config, lib, pkgs, self, microvm, ... }:

{
  imports = [
    ../modules/openclaw.nix
  ];

  # ── Firecracker microVM settings ──────────────────────────────────────────
  microvm.hypervisor = "firecracker";
  microvm.mem        = 512;   # MB — overridden at runtime by vm-launcher
  microvm.vcpu       = 1;     # CPUs — overridden at runtime by vm-launcher

  # ── Kernel — minimal, fast boot ───────────────────────────────────────────
  # Standard (non-hardened) kernel inside the VM; Firecracker provides isolation.
  # microvm.nix handles kernel configuration for Firecracker compatibility.
  boot.kernelPackages = pkgs.linuxPackages;

  # Only virtio drivers needed (Firecracker exposes only virtio devices)
  boot.initrd.availableKernelModules = [
    "virtio_blk"   # block devices (/dev/vda, /dev/vdb, /dev/vdc, /dev/vdd)
    "virtio_pci"   # PCI bus
    "virtio_net"   # network interface
    "virtio_vsock" # Phase 2: vsock for host↔VM messaging (AF_VSOCK)
    "ext4"         # rootfs filesystem
  ];

  # ── Filesystems ───────────────────────────────────────────────────────────
  # /dev/vda — read-only rootfs (dm-verity protected when agentRootHash is set)
  fileSystems."/" = {
    device  = "/dev/vda";
    fsType  = "ext4";
    options = [ "ro" "relatime" ];
  };

  # /dev/vdb — writable runtime overlay (ephemeral, per-boot)
  fileSystems."/var" = {
    device  = "/dev/vdb";
    fsType  = "ext4";
    options = [ "rw" "relatime" ];
  };

  # /dev/vdc — per-agent workspace data (persistent, survives VM restart)
  # Contains: agent config (.openclaw/), memory DB, sessions, .env (API keys)
  fileSystems."/workspace" = {
    device  = "/dev/vdc";
    fsType  = "ext4";
    options = [ "rw" "relatime" ];
  };

  # /dev/vdd — Phase 2: read-only skills volume (shared across all agent VMs)
  # Mounted by vm-launcher as the 4th drive. Contains skill executables + manifests.
  fileSystems."/skills" = {
    device  = "/dev/vdd";
    fsType  = "ext4";
    options = [ "ro" "relatime" ];
  };

  # ── Networking ────────────────────────────────────────────────────────────
  # IP assigned by vm-launcher via Firecracker MMDS or static kernel cmdline
  networking.useDHCP = false;
  networking.interfaces.eth0.useDHCP = true;

  networking.firewall = {
    enable             = true;
    allowedTCPPorts    = [ 18789 ];   # OpenClaw gateway
  };

  # ── OpenClaw gateway ──────────────────────────────────────────────────────
  services.openclaw-gateway = {
    enable       = true;
    port         = 18789;
    stateDir     = "/var/lib/openclaw";
    workspaceDir = "/workspace";
  };

  # ── Minimal environment — no GUI, no SSH (access via vsock in Phase 2) ────
  environment.noXlibs = true;
  services.openssh.enable = false;
  documentation.enable    = false;

  environment.systemPackages = with pkgs; [ curl jq ];

  # ── Nix settings (minimal — agents don't need to build packages) ──────────
  nix.enable = false;

  # ── Locale ────────────────────────────────────────────────────────────────
  time.timeZone      = "UTC";
  i18n.defaultLocale = "en_US.UTF-8";

  system.stateVersion = "24.11";
}
