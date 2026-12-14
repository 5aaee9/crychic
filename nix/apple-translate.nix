{
  lib,
  stdenvNoCC,
  pkgsBuildBuild,
  forDistribution ? false,
}:

(
  if stdenvNoCC.buildPlatform.isDarwin then
    pkgsBuildBuild.swiftPackages.stdenv
  else
    pkgsBuildBuild.stdenvNoCC
).mkDerivation
  (finalAttrs: {
    pname = "crychic-apple-translate";
    version = lib.trim (builtins.readFile ../VERSION);

    __structuredAttrs = true;

    src = lib.fileset.toSource {
      root = ../.;
      fileset = ../native/apple-translate;
    };

    nativeBuildInputs = [
      pkgsBuildBuild.swift
    ]
    ++ lib.optionals (!stdenvNoCC.buildPlatform.isDarwin) [
      pkgsBuildBuild.llvmPackages.clang-unwrapped
      pkgsBuildBuild.lld
      pkgsBuildBuild.rcodesign
    ]
    ++ lib.optionals forDistribution [
      pkgsBuildBuild.removeReferencesTo
      pkgsBuildBuild.rcodesign
    ];

    buildInputs = lib.optionals stdenvNoCC.buildPlatform.isDarwin [
      pkgsBuildBuild.apple-sdk_26
    ];

    dontConfigure = true;

    buildPhase =
      if stdenvNoCC.buildPlatform.isDarwin then
        ''
          runHook preBuild
          mkdir -p "$TMPDIR/module-cache"
          export CLANG_MODULE_CACHE_PATH="$TMPDIR/module-cache"
          swiftc -O -swift-version 5 \
            -module-cache-path "$TMPDIR/module-cache" \
            -sdk "${finalAttrs.passthru.sdk}" \
            -target "${stdenvNoCC.hostPlatform.swift.triple}" \
            -framework AppKit \
            -framework Foundation \
            -framework NaturalLanguage \
            -framework SwiftUI \
            -Xlinker -weak_framework -Xlinker Translation \
            -Xlinker -weak_framework -Xlinker _Translation_SwiftUI \
            -o crychic-apple-translate \
            native/apple-translate/main.swift
          runHook postBuild
        ''
      else
        ''
          runHook preBuild
          mkdir -p res/clang
          swift_lib=$(dirname "$(dirname "$(readlink -f "$(command -v swiftc)")")")/lib/swift
          cp -rs "$swift_lib/clang"/* res/clang/

          mkdir -p "$TMPDIR/module-cache"
          export CLANG_MODULE_CACHE_PATH="$TMPDIR/module-cache"
          swiftc -O -swift-version 5 -c \
            -module-cache-path "$TMPDIR/module-cache" \
            -sdk "${finalAttrs.passthru.sdk}" \
            -target "${stdenvNoCC.hostPlatform.swift.triple}" \
            -resource-dir "$PWD/res" \
            -I "${finalAttrs.passthru.sdk}/usr/lib/swift/shims" \
            -Xfrontend -enable-cross-import-overlays \
            -o main.o \
            native/apple-translate/main.swift

          ${pkgsBuildBuild.llvmPackages.clang-unwrapped}/bin/clang \
            --target=${stdenvNoCC.hostPlatform.swift.triple} \
            -isysroot "${finalAttrs.passthru.sdk}" \
            -fuse-ld=lld \
            --ld-path="${pkgsBuildBuild.lld}/bin/ld64.lld" \
            -mlinker-version=907 \
            -L "${finalAttrs.passthru.sdk}/usr/lib/swift" \
            -framework AppKit \
            -framework Foundation \
            -framework NaturalLanguage \
            -framework SwiftUI \
            -Wl,-weak_framework,Translation \
            -Wl,-weak_framework,_Translation_SwiftUI \
            -o crychic-apple-translate \
            main.o
          runHook postBuild
        '';

    installPhase = ''
      runHook preInstall
      install -Dm755 crychic-apple-translate "$out/bin/crychic-apple-translate"
      runHook postInstall
    '';

    postFixup =
      lib.optionalString forDistribution ''
        for ref in $(grep -aoE "$NIX_STORE/[a-z0-9]{32}-" "$out/bin/crychic-apple-translate" | sort -u); do
          remove-references-to -t "$ref" "$out/bin/crychic-apple-translate"
        done
      ''
      + lib.optionalString (forDistribution || !stdenvNoCC.buildPlatform.isDarwin) ''
        rcodesign sign --binary-identifier crychic.moe.apple-translate "$out/bin/crychic-apple-translate"
      '';

    allowedReferences = if forDistribution then [ ] else null;

    passthru = {
      appleSdkSrc =
        (import pkgsBuildBuild.path { system = stdenvNoCC.hostPlatform.system; }).apple-sdk_26.src;
      sdk =
        if stdenvNoCC.buildPlatform.isDarwin then
          pkgsBuildBuild.apple-sdk_26.sdkroot
        else
          pkgsBuildBuild.fetchurl {
            inherit (finalAttrs.passthru.appleSdkSrc) name urls postFetch;
            hash = finalAttrs.passthru.appleSdkSrc.outputHash;
            recursiveHash = true;
            downloadToTemp = true;
            nativeBuildInputs = [
              pkgsBuildBuild.pbzx
              pkgsBuildBuild.cpio
            ];
          };
    };

    meta = {
      description = "macOS Translation framework helper for Crychic";
      license = lib.licenses.agpl3Plus;
      mainProgram = "crychic-apple-translate";
      platforms = lib.platforms.linux ++ lib.platforms.darwin;
    };
  })
