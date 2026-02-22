# ClawOS host NixOS configuration.
# This is the machine that runs Firecracker microVMs, the eBPF monitor,
# and exposes the vm-launcher API for the clawos CLI.
{ config, lib, pkgs, self, microvm, ... }:

{
  imports = [
    ../modules/base.nix
    ../modules/firecracker.nix
    ../modules/observability.nix
    ../modules/verified-boot.nix
    # Phase 2
    ../modules/orchestrator.nix
    ../modules/identity.nix
    ../modules/control-plane.nix
    ../modules/skill-manager.nix
    ../modules/siem.nix
    # Phase 3 — Ollama host service (routes /api/* from agents)
    ../modules/inference-proxy.nix
    # Phase 3 — Go inference-proxy daemon (rate limiting + usage tracking)
    ../modules/inference-proxy-daemon.nix
    # Phase 3 — TLS termination for the control plane API
    ../modules/tls.nix
  ];

  # ── ClawOS services ───────────────────────────────────────────────────────
  services.clawos-firecracker = {
    enable = true;
    # These paths are populated by `make build-image` / build-agent-image.sh.
    # Override in your hardware-configuration.nix or via nixos-rebuild flags.
    agentKernelPath = "/var/lib/clawos/images/vmlinux";
    agentRootfsPath = "/var/lib/clawos/images/rootfs.img";
    agentRootHash   = "";  # Set to dm-verity root hash when using verified-boot
  };

  services.clawos-observability.enable = true;
  clawos.verifiedBoot.enable           = true;

  # ── Phase 2 services ──────────────────────────────────────────────────────
  services.clawos-orchestrator = {
    enable      = true;
    launcherURL = "http://localhost:2080";
  };

  services.clawos-identity = {
    enable = true;
    # Secrets: set CLAWOS_MASTER_KEY_PATH / CLAWOS_SAML_* / CLAWOS_OIDC_* via
    # a systemd EnvironmentFile, or use agenix / sops-nix for secret management.
    # The identity manager will auto-generate and persist the master key to
    # /var/lib/clawos/master.key on first start if CLAWOS_MASTER_KEY is unset.
  };

  services.clawos-control-plane = {
    enable          = true;
    launcherURL     = "http://localhost:2080";
    orchestratorURL = "http://localhost:2081";
    identityURL     = "http://localhost:2082";
  };

  services.clawos-skill-manager = {
    enable          = true;
    installedSkills = [ pkgs.clawos-skill-web-search ];
  };

  # ── Phase 3: SIEM (disabled by default — enable per-deployment) ───────────
  # services.clawos-siem.enable = true;

  # ── Phase 3: Ollama (disabled by default — enable when running local LLMs) ─
  # services.clawos-inference-proxy = {
  #   enable    = true;
  #   model     = "llama3.2";         # model to pre-pull
  #   acceleration = "none";          # "cuda" or "rocm" for GPU hosts
  # };

  # ── Phase 3: Go inference-proxy daemon ────────────────────────────────────
  # Enabled by default to intercept /v1/* (Anthropic) and /api/* (Ollama)
  # from agent VMs, enforce rate limits, and record token usage.
  services.clawos-inference-proxy-daemon = {
    enable       = true;
    listenAddr   = "10.0.0.1:11435";
    rateLimitRPM = 60;
    # ollamaURL defaults to http://127.0.0.1:11434 — set if Ollama runs elsewhere
  };

  # ── Phase 3: TLS termination ─────────────────────────────────────────────
  # Disabled by default; configure domain + acmeEmail for production.
  #
  # Example for production with Let's Encrypt:
  #   clawos.tls = {
  #     enable    = true;
  #     domain    = "clawos.example.com";
  #     acmeEmail = "ops@example.com";
  #   };
  #
  # Example for internal / dev deployment with self-signed cert:
  #   clawos.tls = {
  #     enable = true;
  #     domain = "clawos.local";   # acmeEmail unset → self-signed
  #   };
  # clawos.tls.enable = false;  # default

  # ── ClawOS CLI ────────────────────────────────────────────────────────────
  environment.systemPackages = [ pkgs.clawos-cli ];

  # ── Host-specific microvm.nix configuration ───────────────────────────────
  # microvm.host provides tooling to manage microVMs declared in nixosConfigurations.
  # ClawOS also supports dynamic VM spawning via vm-launcher (which is the primary path).
  microvm.host.enable = true;

  # ── Hostname ──────────────────────────────────────────────────────────────
  networking.hostName = "clawos-host";
}
