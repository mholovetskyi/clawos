{ lib, buildGoModule }:

buildGoModule {
  pname = "clawos-control-plane";
  version = "0.1.0";

  src = lib.cleanSourceWith {
    src = ../../../controlplane;
    filter = path: type:
      let base = baseNameOf path;
      in !(lib.hasPrefix "." base) && base != "bin";
  };

  vendorHash = lib.fakeHash;

  CGO_ENABLED = 0;

  ldflags = [ "-s" "-w" "-extldflags=-static" ];

  meta = {
    description = "ClawOS control plane web server (REST + SSE + HTMX dashboard)";
    mainProgram = "controlplane";
  };
}
