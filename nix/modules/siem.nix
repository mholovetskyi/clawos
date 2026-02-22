{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-siem;
in {
  options.services.clawos-siem = {
    enable = lib.mkEnableOption "ClawOS SIEM forwarding (rsyslog CEF + OpenTelemetry)";

    siemHost = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "SIEM host to forward events to. Leave empty to disable rsyslog forwarding.";
    };

    siemPort = lib.mkOption {
      type    = lib.types.port;
      default = 601;
      description = "SIEM syslog port (default: 601 for TLS syslog).";
    };

    protocol = lib.mkOption {
      type    = lib.types.enum [ "tcp" "tls" ];
      default = "tls";
      description = "Transport for syslog forwarding: 'tcp' or 'tls'.";
    };

    tlsCACertPath = lib.mkOption {
      type    = lib.types.nullOr lib.types.path;
      default = null;
      description = "CA certificate for TLS syslog. Required when protocol = 'tls'.";
    };

    otelExporterURL = lib.mkOption {
      type    = lib.types.str;
      default = "";
      description = "OpenTelemetry collector endpoint (e.g. http://otel-collector:4318). Leave empty to disable.";
    };

    ebpfLogDir = lib.mkOption {
      type    = lib.types.path;
      default = "/var/log/clawos/ebpf";
      description = "Directory where clawos-monitor writes JSONL audit events.";
    };
  };

  config = lib.mkIf cfg.enable {
    # ── rsyslog forwarding ────────────────────────────────────────────────────
    services.rsyslog = lib.mkIf (cfg.siemHost != "") {
      enable = true;
      extraConfig = let
        transport = if cfg.protocol == "tls"
          then ''
            $DefaultNetstreamDriver gtls
            $DefaultNetstreamDriverCAFile ${cfg.tlsCACertPath}
            $ActionSendStreamDriverMode 1
            $ActionSendStreamDriverAuthMode anon
          ''
          else "";
        action = if cfg.protocol == "tls"
          then "@@(o)${cfg.siemHost}:${toString cfg.siemPort}"
          else "@@${cfg.siemHost}:${toString cfg.siemPort}";
      in ''
        # Module for sending to remote syslog
        module(load="omfwd")

        ${transport}

        # Queue config for reliable delivery
        $ActionQueueType LinkedList
        $ActionQueueFileName clawos-siem-queue
        $ActionQueueMaxDiskSpace 1g
        $ActionQueueSaveOnShutdown on
        $ActionResumeRetryCount -1

        # Forward all clawos-monitor events (CEF format) to SIEM
        if $programname == 'clawos-monitor' then {
          action(
            type="omfwd"
            Target="${cfg.siemHost}"
            Port="${toString cfg.siemPort}"
            Protocol="${if cfg.protocol == "tls" then "tcp" else cfg.protocol}"
            ${lib.optionalString (cfg.protocol == "tls") ''
            StreamDriver="gtls"
            StreamDriverMode="1"
            StreamDriverAuthMode="anon"
            ''}
          )
          stop
        }
      '';
    };

    # ── clawos-monitor CEF output ─────────────────────────────────────────────
    # Extend the observability service to also emit CEF lines to syslog.
    # CEF format: CEF:0|ClawOS|AgentVM|1.0|<syscall>|<comm>|3|agent=<id> pid=<n>
    systemd.services.clawos-observability = lib.mkIf config.services.clawos-observability.enable {
      environment.CLAWOS_CEF_OUTPUT = "syslog";
    };

    # ── OpenTelemetry collector ───────────────────────────────────────────────
    # If otelExporterURL is set, configure opentelemetry-collector to scrape the
    # eBPF JSONL file and export to the provided endpoint.
    systemd.services.clawos-otel-collector = lib.mkIf (cfg.otelExporterURL != "") {
      description = "ClawOS OpenTelemetry log collector";
      wantedBy = [ "multi-user.target" ];
      after = [ "clawos-observability.service" ];

      serviceConfig = {
        ExecStart = "${pkgs.opentelemetry-collector}/bin/otelcol --config=/etc/clawos/otelcol.yaml";
        Restart = "on-failure";
        RestartSec = "5s";
        DynamicUser = true;
        ReadPaths = [ cfg.ebpfLogDir ];
      };
    };

    environment.etc."clawos/otelcol.yaml" = lib.mkIf (cfg.otelExporterURL != "") {
      text = ''
        receivers:
          filelog:
            include: [${cfg.ebpfLogDir}/syscalls.jsonl]
            operators:
              - type: json_parser
                timestamp:
                  parse_from: attributes.timestamp
                  layout: '%Y-%m-%dT%H:%M:%SZ'

        exporters:
          otlphttp:
            endpoint: ${cfg.otelExporterURL}

        service:
          pipelines:
            logs:
              receivers: [filelog]
              exporters: [otlphttp]
      '';
    };
  };
}
