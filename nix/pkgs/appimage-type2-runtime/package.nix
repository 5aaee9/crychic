{
  lib,
  stdenvNoCC,
  fetchurl,
  writeShellApplication,
  gh,
  jq,
  nix,
}:

let
  arch = stdenvNoCC.hostPlatform.parsed.cpu.name;
in
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "appimage-type2-runtime";
  inherit (finalAttrs.passthru.source) version;
  src = fetchurl {
    url = "https://github.com/AppImage/type2-runtime/releases/download/${finalAttrs.version}/runtime-${arch}";
    hash = finalAttrs.passthru.source.hashes.${arch};
  };

  dontUnpack = true;
  dontFixup = true;
  installPhase = ''
    runHook preInstall
    install -Dm755 "$src" "$out/bin/runtime"
    runHook postInstall
  '';

  passthru.source = lib.importJSON ./source.json;

  passthru.updateScript = writeShellApplication {
    name = "update-appimage-type2-runtime";
    meta.platforms = finalAttrs.meta.platforms;
    runtimeInputs = [
      gh
      jq
      nix
    ];
    text = ''
      repo=AppImage/type2-runtime
      version=$(gh api "repos/$repo/releases?per_page=100" | jq -er '
        [.[] | select(.draft or .prerelease | not) | .tag_name | select(test("^[0-9]{8}$"))] | max')
      [[ $version -gt "${finalAttrs.version}" ]] || exit 0
      runtime_hash() {
        nix store prefetch-file --json "https://github.com/$repo/releases/download/$version/runtime-$1" | jq -er .hash
      }
      x86_64=$(runtime_hash x86_64)
      aarch64=$(runtime_hash aarch64)
      jq -n --arg version "$version" --arg x86_64 "$x86_64" --arg aarch64 "$aarch64" \
        '{version: $version, hashes: {x86_64: $x86_64, aarch64: $aarch64}}' > nix/pkgs/appimage-type2-runtime/source.json
    '';
  };

  meta = {
    description = "Runtime for type 2 AppImages";
    homepage = "https://github.com/AppImage/type2-runtime";
    mainProgram = "runtime";
    platforms = [
      "x86_64-linux"
      "aarch64-linux"
    ];
  };
})
