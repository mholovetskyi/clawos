# Nix derivation for openclaw — the OpenClaw AI agent gateway.
#
# Builds the TypeScript monorepo using tsdown, producing the key entry points
# (index.js, entry.js, daemon-cli.js, warning-filter.js) plus the CLI wrapper.
#
# NOTE: OpenClaw uses pnpm-lock.yaml. buildNpmPackage requires package-lock.json.
# We use a postPatch step to convert via `pnpm import`, then let buildNpmPackage
# handle the npm dependency fetch. If pnpm import is unavailable, fall back to
# running npx tsdown directly (same approach as openclawlinux/nix/packages/gateway.nix).
{ lib, buildNpmPackage, nodejs_22, pnpm, makeWrapper }:

buildNpmPackage rec {
  pname   = "openclaw";
  version = "2026.2.22";

  # The openclaw monorepo lives one level up from clawos/ (sibling directory).
  # In the Nix store, the src path must be a derivation or a path expression.
  # Using a filtered source prevents unnecessary rebuilds on non-code changes.
  src = lib.cleanSourceWith {
    src = ../../../.;
    filter = path: type:
      let base = builtins.baseNameOf path; in
      !(lib.hasPrefix "clawos" base)  # exclude this ClawOS directory
      && !(base == "node_modules")
      && !(base == ".git");
  };

  # Replace with the real hash after the first `nix build` attempt:
  #   nix build .#openclaw 2>&1 | grep "got:" | awk '{print $2}'
  npmDepsHash = lib.fakeHash;

  nativeBuildInputs = [ makeWrapper pnpm nodejs_22 ];

  # Convert pnpm lockfile to npm lockfile so buildNpmPackage can fetch deps
  postPatch = ''
    # pnpm import reads pnpm-lock.yaml and writes package-lock.json
    ${pnpm}/bin/pnpm import || true
  '';

  # Use tsdown to transpile the key entry points (avoids the full complex build
  # pipeline which requires canvas bundling scripts and other build-time deps).
  buildPhase = ''
    runHook preBuild

    # Transpile the four core entry points
    npx tsdown \
      src/index.ts \
      src/entry.ts \
      src/cli/daemon-cli.ts \
      src/infra/warning-filter.ts \
      --platform node \
      --format esm \
      --out-dir dist

    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall

    mkdir -p $out/bin $out/lib/openclaw

    # Copy the compiled output and required runtime assets
    cp -r dist          $out/lib/openclaw/
    cp -r node_modules  $out/lib/openclaw/
    cp -r skills        $out/lib/openclaw/
    cp -r extensions    $out/lib/openclaw/ 2>/dev/null || true
    cp    package.json  $out/lib/openclaw/
    cp    openclaw.mjs  $out/lib/openclaw/

    # The CLI entry point is openclaw.mjs which loads dist/entry.js
    makeWrapper ${nodejs_22}/bin/node $out/bin/openclaw \
      --add-flags "$out/lib/openclaw/openclaw.mjs" \
      --set NODE_ENV production

    runHook postInstall
  '';

  meta = with lib; {
    description = "Multi-channel AI gateway with extensible messaging integrations";
    homepage    = "https://github.com/openclaw/openclaw";
    license     = licenses.mit;
    mainProgram = "openclaw";
    platforms   = platforms.linux;
  };
}
