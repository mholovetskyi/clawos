{ lib, buildGoModule }:

buildGoModule {
  pname = "clawos-skill-web-search";
  version = "0.1.0";

  src = lib.cleanSourceWith {
    src = ../../../skills/web-search;
    filter = path: type:
      let base = baseNameOf path;
      in !(lib.hasPrefix "." base) && base != "bin";
  };

  vendorHash = lib.fakeHash;

  CGO_ENABLED = 0;

  ldflags = [ "-s" "-w" "-extldflags=-static" ];

  # Install the manifest.json and AppArmor profile alongside the binary.
  postInstall = ''
    install -Dm644 ${../../../skills/web-search/manifest.json} \
      $out/share/clawos/skills/web-search/manifest.json

    # AppArmor profile for network-limited execution
    mkdir -p $out/share/apparmor.d
    cat > $out/share/apparmor.d/clawos-skill-web-search << 'PROFILE'
#include <tunables/global>

profile clawos-skill-web-search flags=(attach_disconnected) {
  #include <abstractions/base>
  #include <abstractions/ssl_certs>
  #include <abstractions/nameservice>

  # Binary itself
  @{PROC}/@{pid}/fd/ r,

  # Allow outbound HTTPS only
  network inet stream,
  network inet6 stream,

  # DNS
  /etc/resolv.conf r,

  # Deny everything else by default (AppArmor deny rules)
  deny /home/** rwx,
  deny /root/** rwx,
  deny /var/lib/** rwx,
}
PROFILE
  '';

  meta = {
    description = "ClawOS web-search skill (DuckDuckGo Instant Answers)";
    mainProgram = "web-search";
  };
}
