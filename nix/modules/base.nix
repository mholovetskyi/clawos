# ClawOS base host module — minimal, hardened NixOS configuration.
# Applied to the host machine that runs Firecracker microVMs.
{ config, lib, pkgs, ... }:

{
  # ── Boot ──────────────────────────────────────────────────────────────────
  boot.loader.systemd-boot.enable      = true;
  boot.loader.efi.canTouchEfiVariables = true;

  # Hardened kernel with BTF support enabled (required for libbpf CO-RE)
  boot.kernelPackages = pkgs.linuxPackages_hardened;

  # Enable BTF (BPF Type Format) and BPF events — required for eBPF CO-RE.
  # The hardened profile may not include these by default.
  boot.kernelPatches = [
    {
      name  = "clawos-ebpf-support";
      patch = null;
      extraStructuredConfig = with lib.kernel; {
        DEBUG_INFO_BTF         = yes;
        BPF_EVENTS             = yes;
        DEBUG_INFO_REDUCED     = no;  # full BTF requires non-reduced debug info
        DEBUG_INFO_COMPRESSED  = no;
      };
    }
  ];

  # Required kernel modules for KVM, tap networking, and virtio
  boot.kernelModules = [ "kvm" "kvm_intel" "kvm_amd" "tun" "vhost_net" "dm_mod" "dm_verity" ];

  # ── Kernel hardening parameters ───────────────────────────────────────────
  boot.kernel.sysctl = {
    # Restrict kernel log access to root
    "kernel.dmesg_restrict"              = 1;
    # Hide kernel pointers from unprivileged users
    "kernel.kptr_restrict"               = 2;
    # Enable BPF JIT (required for performant eBPF programs)
    "net.core.bpf_jit_enable"            = 1;
    # Prevent unprivileged users from loading BPF programs
    "kernel.unprivileged_bpf_disabled"   = 1;
    # IP forwarding (required for Firecracker VM networking)
    "net.ipv4.ip_forward"                = 1;
    # Prevent unprivileged users from creating user namespaces
    "kernel.unprivileged_userns_clone"   = 0;
  };

  # Use systemd in initrd (required for dm-verity integration)
  boot.initrd.systemd.enable = true;

  # ── No GUI ────────────────────────────────────────────────────────────────
  environment.noXlibs = true;
  services.xserver.enable = lib.mkDefault false;

  # ── Networking ────────────────────────────────────────────────────────────
  networking.hostName = "clawos-host";
  networking.firewall = {
    enable = true;
    # SSH and vm-launcher HTTP API
    allowedTCPPorts = [ 22 2080 ];
  };

  # ── SSH ───────────────────────────────────────────────────────────────────
  services.openssh = {
    enable = true;
    settings.PasswordAuthentication = false;
    settings.PermitRootLogin        = "no";
  };

  # ── Users ─────────────────────────────────────────────────────────────────
  users.users.clawos = {
    isNormalUser = true;
    extraGroups  = [ "wheel" "kvm" ];
    description  = "ClawOS operator";
  };
  security.sudo.wheelNeedsPassword = lib.mkDefault true;

  # ── Base system packages ──────────────────────────────────────────────────
  environment.systemPackages = with pkgs; [
    vim
    git
    curl
    htop
    jq
    firecracker   # Firecracker VMM binary
    cryptsetup    # veritysetup for dm-verity
    bpftool       # BPF inspection utility
    iproute2      # ip tuntap, ip link (for tap device management)
    iptables      # firewall / NAT rules
  ];

  # ── Nix settings ──────────────────────────────────────────────────────────
  nix.settings = {
    experimental-features = [ "nix-command" "flakes" ];
    trusted-users         = [ "root" "clawos" ];
  };

  # ── Locale ────────────────────────────────────────────────────────────────
  time.timeZone    = "UTC";
  i18n.defaultLocale = "en_US.UTF-8";

  system.stateVersion = "24.11";
}
