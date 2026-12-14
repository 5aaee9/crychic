{
  lib,
  swiftPackages,
  swift,
  apple-sdk_26,
  pkgsBuildBuild,
  forDistribution ? false,
}:

swiftPackages.stdenv.mkDerivation {
  pname = "crychic-apple-translate";
  version = lib.trim (builtins.readFile ../VERSION);

  __structuredAttrs = true;

  src = lib.fileset.toSource {
    root = ../.;
    fileset = ../native/apple-translate;
  };

  nativeBuildInputs = [
    swift
  ]
  ++ lib.optionals forDistribution [
    pkgsBuildBuild.removeReferencesTo
    pkgsBuildBuild.rcodesign
  ];

  buildInputs = [
    apple-sdk_26
  ];

  dontConfigure = true;

  buildPhase = ''
    runHook preBuild
    swiftc -O -swift-version 5 \
      -sdk "${apple-sdk_26.sdkroot}" \
      -target "${swiftPackages.stdenv.hostPlatform.swift.triple}" \
      -framework AppKit \
      -framework Foundation \
      -framework NaturalLanguage \
      -framework SwiftUI \
      -Xlinker -weak_framework -Xlinker Translation \
      -Xlinker -weak_framework -Xlinker _Translation_SwiftUI \
      -o crychic-apple-translate \
      native/apple-translate/main.swift
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    install -Dm755 crychic-apple-translate "$out/bin/crychic-apple-translate"
    runHook postInstall
  '';

  postFixup = lib.optionalString forDistribution ''
    for ref in $(grep -aoE "$NIX_STORE/[a-z0-9]{32}-" "$out/bin/crychic-apple-translate" | sort -u); do
      remove-references-to -t "$ref" "$out/bin/crychic-apple-translate"
    done
    rcodesign sign --binary-identifier crychic.moe.apple-translate "$out/bin/crychic-apple-translate"
  '';

  meta = {
    description = "macOS Translation framework helper for Crychic";
    license = lib.licenses.agpl3Plus;
    mainProgram = "crychic-apple-translate";
    platforms = lib.platforms.darwin;
  };
}
