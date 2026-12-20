{
  lib,
  stdenvNoCC,
  pkgsBuildBuild,
  crychic-unwrapped,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-setup";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;
  dontUnpack = true;

  nativeBuildInputs = [
    pkgsBuildBuild.go_latest
    finalAttrs.passthru.unwrapped.nsgo
  ];

  allowedReferences = [ ];

  buildCommand = ''
    mkdir -p payload "$out"
    install -m644 ${finalAttrs.passthru.unwrapped}/bin/crychic.exe payload/crychic.exe
    install -m644 ${../../../LICENSE} payload/LICENSE
    install -m644 ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      payload/THIRD_PARTY_NOTICES.txt

    export HOME="$TMPDIR"
    export GOCACHE="$TMPDIR/go-cache"
    export GOPROXY=off
    export GOTOOLCHAIN=local

    nsgo package \
      -target ${finalAttrs.passthru.target} \
      -from payload \
      -exe crychic.exe \
      -version ${finalAttrs.version} \
      -icon ${finalAttrs.passthru.unwrapped.windowsResources.icon} \
      -o "$out/crychic-setup.exe" \
      ${finalAttrs.passthru.nsgoConfig}/cmd/crychic
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    target = "windows_${if stdenvNoCC.hostPlatform.isAarch64 then "arm64" else "x64"}";
    nsgoConfig = lib.fileset.toSource {
      root = ../../..;
      fileset = lib.fileset.unions [
        ../../../cmd/crychic/nsgo.yaml
        ../../../assets
        ../../../internal/locales
      ];
    };
  };
})
