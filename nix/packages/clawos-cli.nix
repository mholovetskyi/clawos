# Nix derivation for clawos-cli — the ClawOS agent management CLI.
{ lib, buildGoModule }:

buildGoModule rec {
  pname   = "clawos-cli";
  version = "0.1.0";

  src = ../../../cli;

  # Replace with real hash after first build:
  #   nix build .#clawos-cli 2>&1 | grep "got:" | awk '{print $2}'
  vendorHash = lib.fakeHash;

  meta = with lib; {
    description = "ClawOS agent lifecycle management CLI";
    homepage    = "https://github.com/clawos/clawos";
    license     = licenses.mit;
    mainProgram = "clawos";
    platforms   = platforms.linux;
  };
}
