{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-inference-proxy;
in {
  options.services.clawos-inference-proxy = {
    enable = lib.mkEnableOption "ClawOS host-side LLM inference proxy (Ollama)";

    model = lib.mkOption {
      type    = lib.types.str;
      default = "llama3.2";
      description = "Default Ollama model to pre-pull on startup.";
    };

    acceleration = lib.mkOption {
      type    = lib.types.enum [ "none" "cuda" "rocm" ];
      default = "none";
      description = "GPU acceleration backend for Ollama.";
    };

    listenAddr = lib.mkOption {
      type    = lib.types.str;
      default = "10.0.0.1";
      description = "IP address for Ollama to listen on. Default is the VM bridge IP.";
    };

    listenPort = lib.mkOption {
      type    = lib.types.port;
      default = 11434;
      description = "Port for Ollama to listen on.";
    };

    bridgeInterface = lib.mkOption {
      type    = lib.types.str;
      default = "clawos-br0";
      description = "Bridge interface name (used for firewall scoping).";
    };
  };

  config = lib.mkIf cfg.enable {
    # Enable Ollama service, bound to bridge IP only.
    services.ollama = {
      enable = true;
      acceleration = if cfg.acceleration == "none" then null else cfg.acceleration;
      host = cfg.listenAddr;
      port = cfg.listenPort;
    };

    # Firewall: allow Ollama only from VM bridge, not from WAN.
    # networking.firewall.allowedTCPPorts should NOT include 11434 globally.
    networking.firewall.interfaces.${cfg.bridgeInterface} = {
      allowedTCPPorts = [ cfg.listenPort ];
    };

    # Optionally pre-pull the configured model after Ollama starts.
    systemd.services.clawos-ollama-pull = {
      description = "Pre-pull default Ollama model for ClawOS agents";
      wantedBy    = [ "multi-user.target" ];
      after       = [ "ollama.service" ];
      requires    = [ "ollama.service" ];
      # Only run once; use RemainAfterExit to avoid repeated pulls.
      serviceConfig = {
        Type             = "oneshot";
        RemainAfterExit  = true;
        ExecStart        = "${pkgs.ollama}/bin/ollama pull ${cfg.model}";
        Environment      = [
          "OLLAMA_HOST=http://${cfg.listenAddr}:${toString cfg.listenPort}"
        ];
      };
    };

    # Ensure agent VMs know where to find the host inference endpoint.
    # vm-launcher will inject OLLAMA_HOST into /workspace/.env for each VM.
    environment.etc."clawos/inference.env".text = ''
      OLLAMA_HOST=http://${cfg.listenAddr}:${toString cfg.listenPort}
      OLLAMA_MODEL=${cfg.model}
    '';
  };
}
