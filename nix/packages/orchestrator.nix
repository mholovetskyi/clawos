{ lib, buildGoModule }:

buildGoModule {
  pname = "clawos-orchestrator";
  version = "0.1.0";

  src = lib.cleanSourceWith {
    src = ../../../orchestrator;
    filter = path: type:
      let base = baseNameOf path;
      in !(lib.hasPrefix "." base) && base != "bin";
  };

  vendorHash = lib.fakeHash;

  CGO_ENABLED = 0;

  ldflags = [ "-s" "-w" "-extldflags=-static" ];

  meta = {
    description = "ClawOS multi-agent orchestrator daemon";
    mainProgram = "orchestrator";
  };
}
