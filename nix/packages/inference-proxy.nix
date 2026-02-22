# Nix derivation for inference-proxy — Phase 3 LLM API proxy.
# Routes /api/* → Ollama and /v1/* → Anthropic with per-agent rate limiting
# and token usage tracking.
{ lib, buildGoModule }:

buildGoModule rec {
  pname   = "inference-proxy";
  version = "0.1.0";

  src = ../../../inference-proxy;

  # Replace with real hash after first build:
  #   nix build .#inference-proxy 2>&1 | grep "got:" | awk '{print $2}'
  vendorHash = lib.fakeHash;

  meta = with lib; {
    description = "ClawOS inference proxy — LLM API gateway for agent VMs";
    homepage    = "https://github.com/clawos/clawos";
    license     = licenses.mit;
    mainProgram = "inference-proxy";
    platforms   = platforms.linux;
  };
}
