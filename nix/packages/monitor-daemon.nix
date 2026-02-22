# Nix derivation for monitor-daemon — the eBPF syscall monitor.
# Compiles the eBPF program with clang and the userspace daemon with gcc.
{ lib, stdenv, clang, llvm, libbpf, pkg-config, linuxHeaders }:

stdenv.mkDerivation rec {
  pname   = "monitor-daemon";
  version = "0.1.0";

  src = ../../../observability;

  nativeBuildInputs = [ clang llvm pkg-config ];
  buildInputs       = [ libbpf linuxHeaders ];

  makeFlags = [
    "CLANG=${clang}/bin/clang"
    "LIBBPF_INCLUDES=${libbpf.dev}/include"
    "LIBBPF_LIBS=${libbpf}/lib"
  ];

  installPhase = ''
    runHook preInstall
    mkdir -p $out/bin $out/lib/bpf
    cp monitor-daemon        $out/bin/
    cp syscall-monitor.bpf.o $out/lib/bpf/
    runHook postInstall
  '';

  meta = with lib; {
    description = "ClawOS eBPF syscall monitor daemon";
    homepage    = "https://github.com/clawos/clawos";
    license     = licenses.gpl2Only;   # eBPF programs must be GPL-compatible
    mainProgram = "monitor-daemon";
    platforms   = platforms.linux;
  };
}
