{
  lib,
  stdenvNoCC,
  callPackage,
  llvmPackages,
  crychic-unwrapped,
}:

# Unsigned: the signing key never enters a derivation.
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-ipa";
  inherit (crychic-unwrapped) version src;

  __structuredAttrs = true;

  nativeBuildInputs = [
    crychic-unwrapped.go
    finalAttrs.passthru.nsgo
    # nsgo links for iOS with clang and ld64.lld, without Apple's SDK.
    llvmPackages.clang-unwrapped
    llvmPackages.bintools-unwrapped
  ];

  allowedReferences = [ ];

  env = {
    GOFLAGS = "-mod=vendor";
    GOPROXY = "off";
    GOTOOLCHAIN = "local";
    NSGO_DOWNLOADS_DIR = finalAttrs.passthru.downloads;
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

    # Only Xcode compiles assets/logo/ios/crychic.icon; this is the same drawing.
    install -Dm644 assets/logo/android/crychic_play_store.svg cmd/crychic/assets/Icon.svg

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
      -ldflags "''${ldflags[*]}" \
      -output "$TMPDIR/dist"

    # allowedReferences sees no paths in a compressed package.
    if grep -rlaF "$NIX_STORE/" "$TMPDIR"/dist/*/Crychic.app; then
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
    nsgo = callPackage ./nsgo.nix { };
    downloads = callPackage ./downloads.nix { inherit (finalAttrs.passthru) nsgo; };
  };
})
