# Nix derivation for vm-launcher — the Firecracker VM lifecycle daemon.
{ lib, buildGoModule }:

buildGoModule rec {
  pname   = "vm-launcher";
  version = "0.1.0";

  src = ../../../vm;

  # Replace with real hash after first build:
  #   nix build .#vm-launcher 2>&1 | grep "got:" | awk '{print $2}'
  vendorHash = lib.fakeHash;

  meta = with lib; {
    description = "ClawOS Firecracker VM lifecycle daemon";
    homepage    = "https://github.com/clawos/clawos";
    license     = licenses.mit;
    mainProgram = "vm-launcher";
    platforms   = platforms.linux;
  };
}
