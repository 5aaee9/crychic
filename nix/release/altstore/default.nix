{
  lib,
  linkFarm,
  runCommand,
  writeShellApplication,
  writeText,
  renderSvgIcons,
  awscli2,
  coreutils,
  gawk,
  jq,
  python3,
  expired-builds,
  # The iOS distribution's.
  unwrapped,
  ipa,
}:
let
  inherit (unwrapped) versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
  homepage = "https://github.com/crychic-dev/crychic";
  url = "https://updates.crychic.moe/altstore";

  # What the source says of this build, read from the IPA.
  app = runCommand "crychic-altstore-app.json" { nativeBuildInputs = [ python3 ]; } ''
    python3 ${./app.py} ${ipa}/crychic.ipa $out
  '';

  # Each channel's source, without its versions, which the release adds.
  sourceFor =
    b:
    let
      name = "Crychic" + lib.optionalString (b != "stable") " ${lib.toSentenceCase b}";
    in
    writeText "altstore-${b}.json" (
      builtins.toJSON {
        inherit name;
        identifier = "moe.crychic.altstore.${b}";
        subtitle = "Crychic's ${b} builds for iPhone and iPad.";
        iconURL = "${url}/icon.png";
        website = homepage;
        apps = [
          {
            inherit name;
            developerName = "Crychic Contributors";
            subtitle = "Matrix client";
            localizedDescription = "Crychic is a native Matrix client focused on predictable behaviour, end-to-end encryption, spaces, threads, and responsive message browsing.";
            iconURL = "${url}/icon.png";
            category = "social";
          }
        ];
        news = [ ];
      }
    );
  sources = linkFarm "crychic-altstore-sources" (
    map
      (b: {
        name = "${b}.json";
        path = sourceFor b;
      })
      [
        "stable"
        "beta"
        "canary"
      ]
  );
  icon = renderSvgIcons {
    name = "crychic-altstore-icon";
    svg = ../../../assets/logo/crychic.svg;
    sizes = [ 512 ];
  };
in
writeShellApplication {
  name = "altstore-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    awscli2
    coreutils
    expired-builds
    gawk
    jq
  ];
  runtimeEnv = {
    BRANCH = branch;
    BUILD_NUMBER = versionInfo.buildNumber;
    IPA = "${ipa}/crychic.ipa";
    IPA_NAME = "${unwrapped.releasePrefix}.ipa";
    ALTSTORE_URL = url;
    ALTSTORE_APP = app;
    ALTSTORE_SOURCES = sources;
    ALTSTORE_ICON = "${icon}/512.png";
    RELEASE_DATE = versionInfo.releaseDate;
  };
  passthru = { inherit app sources; };
  text = builtins.readFile ../../../scripts/release/altstore-release;
}
