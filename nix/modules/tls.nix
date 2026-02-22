# ClawOS TLS termination module.
#
# Configures nginx as a TLS-terminating reverse proxy in front of the
# ClawOS control plane (port 8080). Supports two certificate modes:
#
#   ACME / Let's Encrypt  — set clawos.tls.acmeEmail to a valid address
#   Self-signed (default) — generated at activation time for dev/internal use
#
# Usage in host.nix:
#   clawos.tls = {
#     enable    = true;
#     domain    = "clawos.example.com";
#     acmeEmail = "ops@example.com";   # omit for self-signed
#   };
{ config, lib, pkgs, ... }:

let
  cfg = config.clawos.tls;
  selfSignedCert = "/var/lib/clawos/tls/cert.pem";
  selfSignedKey  = "/var/lib/clawos/tls/key.pem";
  acmeCert       = "/var/lib/acme/${cfg.domain}/fullchain.pem";
  acmeKey        = "/var/lib/acme/${cfg.domain}/key.pem";
  certFile       = if cfg.acmeEmail != null then acmeCert else selfSignedCert;
  keyFile        = if cfg.acmeEmail != null then acmeKey  else selfSignedKey;
in {
  options.clawos.tls = {
    enable = lib.mkEnableOption "TLS termination for the ClawOS control plane via nginx";

    domain = lib.mkOption {
      type        = lib.types.str;
      default     = "clawos.local";
      description = "Fully-qualified domain name for the TLS certificate.";
    };

    acmeEmail = lib.mkOption {
      type        = lib.types.nullOr lib.types.str;
      default     = null;
      description = ''
        Email address for ACME/Let's Encrypt certificate issuance.
        Set this for production deployments with a valid domain.
        When null (default), a self-signed certificate is generated.
      '';
    };

    controlPlanePort = lib.mkOption {
      type    = lib.types.port;
      default = 8080;
      description = "Internal HTTP port of the control plane (nginx proxies to this).";
    };

    httpsPort = lib.mkOption {
      type    = lib.types.port;
      default = 443;
      description = "External HTTPS port exposed to clients.";
    };

    httpRedirectPort = lib.mkOption {
      type    = lib.types.port;
      default = 80;
      description = "HTTP port used for ACME challenges and HTTPS redirect.";
    };
  };

  config = lib.mkIf cfg.enable {
    # ── ACME / Let's Encrypt ──────────────────────────────────────────────────
    security.acme = lib.mkIf (cfg.acmeEmail != null) {
      acceptTerms = true;
      defaults.email = cfg.acmeEmail;
    };

    # ── Self-signed certificate (dev / local use) ─────────────────────────────
    # Generated once at activation time; skipped if cert already exists.
    system.activationScripts.clawos-tls-selfsigned = lib.mkIf (cfg.acmeEmail == null) {
      deps = [];
      text = ''
        CERT_DIR=/var/lib/clawos/tls
        mkdir -p "$CERT_DIR"
        if [ ! -f "${selfSignedCert}" ]; then
          echo "clawos-tls: generating self-signed certificate for ${cfg.domain}"
          ${pkgs.openssl}/bin/openssl req -x509 \
            -newkey rsa:4096 \
            -days 3650 \
            -nodes \
            -keyout "${selfSignedKey}" \
            -out    "${selfSignedCert}" \
            -subj   "/CN=${cfg.domain}/O=ClawOS" \
            -addext "subjectAltName=DNS:${cfg.domain},DNS:localhost,IP:127.0.0.1"
          chmod 640 "${selfSignedKey}"
          chown root:nginx "${selfSignedKey}" 2>/dev/null || true
        fi
      '';
    };

    # ── nginx TLS reverse proxy ───────────────────────────────────────────────
    services.nginx = {
      enable                  = true;
      recommendedTlsSettings  = true;
      recommendedOptimisation = true;
      recommendedProxySettings = true;
      recommendedGzipSettings = true;

      # HTTP → HTTPS redirect (also serves ACME challenges via .well-known)
      virtualHosts."_redirect" = {
        listen = [{ addr = "0.0.0.0"; port = cfg.httpRedirectPort; }];
        locations."/.well-known/acme-challenge/" = lib.mkIf (cfg.acmeEmail != null) {
          root = "/var/lib/acme/.challenges";
        };
        locations."/" = {
          return = "301 https://${cfg.domain}$request_uri";
        };
      };

      virtualHosts."${cfg.domain}" = {
        listen = [{ addr = "0.0.0.0"; port = cfg.httpsPort; ssl = true; }];

        sslCertificate    = certFile;
        sslCertificateKey = keyFile;
        enableACME        = cfg.acmeEmail != null;

        # ── Security headers ─────────────────────────────────────────────────
        extraConfig = ''
          add_header Strict-Transport-Security "max-age=63072000; includeSubDomains; preload" always;
          add_header X-Content-Type-Options    "nosniff"       always;
          add_header X-Frame-Options           "DENY"          always;
          add_header X-XSS-Protection          "1; mode=block" always;
          add_header Referrer-Policy           "no-referrer"   always;
        '';

        # ── Proxy to control plane ───────────────────────────────────────────
        locations."/" = {
          proxyPass       = "http://127.0.0.1:${toString cfg.controlPlanePort}";
          proxyWebsockets = true;
          extraConfig = ''
            proxy_read_timeout  90s;
            proxy_send_timeout  90s;
            proxy_set_header    X-Forwarded-Proto https;
          '';
        };
      };
    };

    # Open TLS and HTTP redirect ports in the firewall.
    networking.firewall.allowedTCPPorts = [ cfg.httpsPort cfg.httpRedirectPort ];
  };
}
