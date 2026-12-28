{
  lib,
  stdenvNoCC,
  runCommand,
  buildPackages,
  pkgsBuildBuild,
  crychic-unwrapped,
  crychic-ffmpeg,
  crychic-tinyasr,
}:

# Signed ad hoc, claiming the app group the app and its share extension
# share, for AltStore and SideStore to sign again with the user's team. The
# signing key of a distribution build never enters a derivation.
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-ipa";
  inherit (crychic-unwrapped) version src;

  __structuredAttrs = true;

  nativeBuildInputs = [
    crychic-unwrapped.go
    finalAttrs.passthru.nsgo
    # nsgo links for iOS with clang and ld64.lld against SDKROOT, and ar packs
    # the share extension's Go archive. The build platform's LLVM names them
    # without the iOS target's prefix.
    pkgsBuildBuild.llvmPackages.clang-unwrapped
    pkgsBuildBuild.llvmPackages.bintools-unwrapped
    # Signs the IPA ad hoc (-sign -).
    pkgsBuildBuild.rcodesign
  ];

  allowedReferences = [ ];

  env = {
    GOFLAGS = "-mod=vendor";
    GOPROXY = "off";
    GOTOOLCHAIN = "local";
    SDKROOT = "${buildPackages.iphoneos-sdk}/${buildPackages.iphoneos-sdk.sdkName}";
    NSGO_NATIVES_DIR = finalAttrs.passthru.natives;
  };

  # The version and commit the app shows.
  ldflags = lib.filter (
    flag: lib.hasPrefix "-X crychic.buildVersion=" flag || lib.hasPrefix "-X crychic.buildCommit=" flag
  ) crychic-unwrapped.ldflags;

  buildPhase = ''
    runHook preBuild

    cp -r --reflink=auto ${crychic-unwrapped.goModules} vendor
    # Go vendoring omits the SQLCipher license under engine/.
    sqliteNotice=vendor/github.com/liustack/sqlite/NOTICE.md
    chmod u+w "$sqliteNotice"
    printf "\nSQLCipher\n\n" >> "$sqliteNotice"
    cat ${../../pkgs/crychic/SQLCIPHER-LICENSE} >> "$sqliteNotice"

    # nixpkgs' Go compiles in paths of the store for /etc/services, /etc/protocols and /etc/mime.types.
    cp -r --reflink=auto ${crychic-unwrapped.go}/share/go "$TMPDIR/goroot"
    chmod -R u+w "$TMPDIR/goroot"
    for file in $(grep -rl "$NIX_STORE/" "$TMPDIR"/goroot/src/{net,mime}); do
      sed -Ei "s|$NIX_STORE/[^/]+||" "$file"
    done
    export GOROOT="$TMPDIR/goroot"

    export HOME="$TMPDIR"
    export GOCACHE="$TMPDIR/go-cache"
    cd cmd/crychic
    nsgo i18n
    nsgo build \
      -target ios \
      -id ${finalAttrs.passthru.appID} \
      -version ${crychic-unwrapped.versionInfo.shortVersion} \
      -build-number ${toString crychic-unwrapped.versionInfo.versionCode} \
      -sign - \
      -ldflags "''${ldflags[*]}" \
      -output "$TMPDIR/dist"

    # allowedReferences sees no paths in a compressed package. A removed
    # reference's hash is all e, which no store path's hash, of Nix's base 32,
    # holds: FFmpeg's libraries keep their configure flags so.
    if grep -rlaE "$NIX_STORE/[0-9a-df-np-sv-z]{32}-" "$TMPDIR"/dist/*/Crychic.app; then
      echo "the app names files of the Nix store" >&2
      exit 1
    fi

    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    install -Dm644 "$TMPDIR"/dist/releases/*.ipa "$out/crychic.ipa"
    runHook postInstall
  '';

  dontFixup = true;

  passthru = {
    # Android's, not the desktop's.
    appID = "moe.crychic.app";
    inherit (crychic-unwrapped) nsgo;
    ffmpeg = crychic-ffmpeg;
    tinyasr = crychic-tinyasr;
    # The frameworks nsgo packages in place of nsgo-media's prebuilt FFmpeg,
    # and TinyASR, which only this folder provides, each with the licenses of
    # this build.
    natives = runCommand "crychic-ios-natives" { } ''
      mkdir -p $out/ios
      add() {
        for framework in "$1"/Frameworks/*.framework; do
          name=$(basename "$framework" .framework)
          ln -s "$framework/$name" "$out/ios/$name.framework"
          ln -s "$2" "$out/ios/$name.framework.licenses"
        done
      }
      add ${lib.getLib crychic-ffmpeg} ${crychic-ffmpeg.out}/share/licenses/crychic-ffmpeg
      add ${crychic-tinyasr} ${crychic-tinyasr}/share/licenses/crychic-tinyasr
    '';
  };
})
