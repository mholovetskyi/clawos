{ config, lib, pkgs, ... }:

let cfg = config.services.clawos-identity;
in {
  options.services.clawos-identity = {
    enable = lib.mkEnableOption "ClawOS identity manager";

    listenAddr = lib.mkOption {
      type    = lib.types.str;
      default = ":2082";
      description = "HTTP API listen address.";
    };

    dbPath = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/identity.db";
      description = "SQLite database path.";
    };

    signingKeyPath = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/signing.key";
      description = "Ed25519 signing key path (auto-generated if absent).";
    };

    masterKeyFile = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "File containing the 64-char hex AES-256-GCM master key.";
    };

    samlMetadataURL = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "SAML IDP metadata URL. Leave empty to disable SAML.";
    };

    samlEntityID = lib.mkOption {
      type    = lib.types.str;
      default = "https://clawos.local/saml";
      description = "SAML SP entity ID.";
    };

    samlCertPath = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "Path to RSA certificate PEM for SAML SP.";
    };

    samlKeyPath = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "Path to RSA private key PEM for SAML SP.";
    };

    oidcIssuer = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "OIDC issuer URL. Leave empty to disable OIDC.";
    };

    oidcClientID = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "OIDC client ID.";
    };

    oidcClientSecretFile = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "File containing the OIDC client secret.";
    };

    package = lib.mkOption {
      type    = lib.types.package;
      default = pkgs.clawos-identity-manager;
      description = "The identity-manager package to use.";
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.clawos-identity = {
      description = "ClawOS Identity Manager";
      wantedBy    = [ "multi-user.target" ];
      after       = [ "network.target" ];

      # Load secrets from files at unit start
      script = let
        masterKeyExport = lib.optionalString (cfg.masterKeyFile != null)
          "export CLAWOS_MASTER_KEY=$(cat ${cfg.masterKeyFile})";
        oidcSecretExport = lib.optionalString (cfg.oidcClientSecretFile != null)
          "export CLAWOS_OIDC_CLIENT_SECRET=$(cat ${cfg.oidcClientSecretFile})";
      in ''
        ${masterKeyExport}
        ${oidcSecretExport}
        exec ${cfg.package}/bin/identity
      '';

      environment = {
        CLAWOS_IDENTITY_ADDR      = cfg.listenAddr;
        CLAWOS_IDENTITY_DB        = cfg.dbPath;
        CLAWOS_SIGNING_KEY_PATH   = cfg.signingKeyPath;
        CLAWOS_SAML_METADATA_URL  = cfg.samlMetadataURL;
        CLAWOS_SAML_ENTITY_ID     = cfg.samlEntityID;
        CLAWOS_SAML_CERT_PATH     = lib.optionalString (cfg.samlCertPath != null) cfg.samlCertPath;
        CLAWOS_SAML_KEY_PATH      = lib.optionalString (cfg.samlKeyPath != null) cfg.samlKeyPath;
        CLAWOS_OIDC_ISSUER        = cfg.oidcIssuer;
        CLAWOS_OIDC_CLIENT_ID     = cfg.oidcClientID;
      };

      serviceConfig = {
        Type            = "simple";
        Restart         = "on-failure";
        RestartSec      = "3s";
        DynamicUser     = true;
        StateDirectory  = "clawos";
        NoNewPrivileges = true;
        ProtectSystem   = "strict";
        ProtectHome     = true;
        PrivateTmp      = true;
        ReadWritePaths  = [ "/var/lib/clawos" ];
      };
    };
  };
}
