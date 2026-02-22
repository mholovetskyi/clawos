{ lib, buildGoModule }:

buildGoModule {
  pname = "clawos-identity-manager";
  version = "0.1.0";

  src = lib.cleanSourceWith {
    src = ../../../identity;
    filter = path: type:
      let base = baseNameOf path;
      in !(lib.hasPrefix "." base) && base != "bin";
  };

  vendorHash = lib.fakeHash;

  CGO_ENABLED = 0;

  ldflags = [ "-s" "-w" "-extldflags=-static" ];

  meta = {
    description = "ClawOS identity manager (SAML/OIDC + Ed25519 agent identities)";
    mainProgram = "identity";
  };
}
