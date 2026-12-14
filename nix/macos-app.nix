{
  lib,
  pkgsBuildBuild,
  crychic-unwrapped,
  apple-translate ? null,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-app";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = with pkgsBuildBuild; [
    librsvg
    libicns
    rcodesign
  ];

  infoPlist = pkgsBuildBuild.replaceVars ../assets/contrib/macos/Info.plist.in {
    inherit (finalAttrs.passthru.unwrapped) appID version;
    inherit (finalAttrs.passthru) developmentRegion;
    localizations = finalAttrs.passthru.localizationsPlist;
  };

  buildCommand = ''
    app=$out/Applications/Crychic.app
    install -Dm755 ${lib.getExe finalAttrs.passthru.unwrapped} $app/Contents/MacOS/crychic
    install -Dm644 "$infoPlist" $app/Contents/Info.plist

    # The darwin icon carries its own squircle.
    for size in 16 32 48 128 256 512 1024; do
      rsvg-convert -w $size -h $size ${../assets/logo/darwin/crychic.svg} -o icon-$size.png
    done
    mkdir -p $app/Contents/Resources
    install -Dm644 ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      $app/Contents/Resources/THIRD_PARTY_NOTICES.txt
    png2icns $app/Contents/Resources/AppIcon.icns icon-*.png

  ''
  + lib.optionalString (finalAttrs.passthru.appleTranslate != null) ''
    install -Dm755 ${lib.getExe finalAttrs.passthru.appleTranslate} $app/Contents/Helpers/crychic-apple-translate
    rcodesign sign $app/Contents/Helpers/crychic-apple-translate
  ''
  + ''
    # Seal Info.plist, helpers, and the icon too.
    rcodesign sign $app
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    appleTranslate = apple-translate;
    developmentRegion = "en";
    localizations = [
      finalAttrs.passthru.developmentRegion
    ]
    ++ lib.sort builtins.lessThan (
      lib.filter (lang: lang != finalAttrs.passthru.developmentRegion) (
        map (lib.removeSuffix ".yaml") (
          lib.attrNames (
            lib.filterAttrs (name: type: type == "regular" && lib.hasSuffix ".yaml" name) (
              builtins.readDir ../internal/locales
            )
          )
        )
      )
    );
    localizationsPlist = lib.concatMapStringsSep "\n\t\t" (
      lang: "<string>${lib.escapeXML lang}</string>"
    ) finalAttrs.passthru.localizations;
  };
})
