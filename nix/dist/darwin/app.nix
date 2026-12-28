{
  lib,
  stdenvNoCC,
  replaceVars,
  renderSvgIcons,
  libicns,
  rcodesign,
  crychic-unwrapped,
  crychic-ffmpeg,
  crychic-tinyasr,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-app";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    libicns
    rcodesign
  ];

  infoPlist = replaceVars ../../../assets/contrib/macos/Info.plist.in {
    inherit (finalAttrs.passthru.unwrapped) appID;
    inherit (finalAttrs.passthru.unwrapped.versionInfo) shortVersion buildNumber;
    inherit (finalAttrs.passthru) developmentRegion;
    localizations = finalAttrs.passthru.localizationsPlist;
    minimumSystemVersion = stdenvNoCC.hostPlatform.darwinMinVersion;
  };

  buildCommand = ''
    app=$out/Applications/Crychic.app
    install -Dm755 ${lib.getExe finalAttrs.passthru.unwrapped} $app/Contents/MacOS/crychic
    install -Dm644 "$infoPlist" $app/Contents/Info.plist

    mkdir -p $app/Contents/Resources
    install -Dm644 ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      $app/Contents/Resources/THIRD_PARTY_NOTICES.txt
    png2icns $app/Contents/Resources/AppIcon.icns ${finalAttrs.passthru.icons}/*.png

    # nsgo-media loads FFmpeg from the bundle's Frameworks, as
    # lib<name>.<major>.dylib.
    find ${lib.getLib crychic-ffmpeg}/lib -regex '.*/lib[a-z]+\.[0-9]+\.dylib' \
      -exec install -Dm644 -t $app/Contents/Frameworks {} +
    cp -r ${crychic-ffmpeg.out}/share/licenses/crychic-ffmpeg $app/Contents/Resources/ffmpeg-licenses
    install -Dm644 ${lib.getLib crychic-tinyasr}/lib/libtinyasr.dylib $app/Contents/Frameworks/libtinyasr.dylib
    cp -r ${crychic-tinyasr.out}/share/licenses/crychic-tinyasr $app/Contents/Resources/tinyasr-licenses

    # Seal Info.plist and the icon too.
    rcodesign sign $app
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    ffmpeg = crychic-ffmpeg;
    tinyasr = crychic-tinyasr;
    # The darwin icon carries its own squircle.
    icons = renderSvgIcons {
      name = "crychic-darwin-icons";
      svg = ../../../assets/logo/darwin/crychic.svg;
      sizes = [
        16
        32
        48
        128
        256
        512
        1024
      ];
    };
    developmentRegion = "en";
    localizations = [
      finalAttrs.passthru.developmentRegion
    ]
    ++ lib.sort builtins.lessThan (
      lib.filter (lang: lang != finalAttrs.passthru.developmentRegion) (
        map (lib.removeSuffix ".yaml") (
          lib.attrNames (
            lib.filterAttrs (name: type: type == "regular" && lib.hasSuffix ".yaml" name) (
              builtins.readDir ../../../internal/locales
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
