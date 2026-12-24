{
  lib,
  linkFarm,
  writeShellApplication,
  writeText,
  runCommand,
  librsvg,
  apksigner,
  awscli2,
  coreutils,
  fdroidserver,
  gawk,
  jdk21_headless,
  jq,
  crychic-unwrapped,
  expired-builds,
  apk,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
  homepage = "https://github.com/crychic-dev/crychic";

  # fdroidserver reads YAML, which JSON is.
  configFor =
    b:
    writeText "fdroid-${b}-config.yml" (
      builtins.toJSON {
        repo_url = "https://updates.crychic.moe/fdroid/${b}/repo";
        repo_name = "Crychic" + lib.optionalString (b != "stable") " ${lib.toSentenceCase b}";
        repo_description = "Crychic's ${b} builds for Android.";
        repo_icon = "icon.png";
        archive_older = 0;
        keystore = "keystore.p12";
        repo_keyalias = "fdroid";
        keystorepass.env = "FDROID_KEYSTORE_PASSWORD";
        keypass.env = "FDROID_KEYSTORE_PASSWORD";
      }
    );
  configs = linkFarm "crychic-fdroid-configs" (
    map
      (b: {
        name = "${b}/config.yml";
        path = configFor b;
      })
      [
        "stable"
        "beta"
        "canary"
      ]
  );
  metadata = writeText "${apk.appID}.yml" (
    builtins.toJSON {
      Name = "Crychic";
      Summary = "Matrix client";
      Description = "Crychic is a native Matrix client focused on predictable behaviour, end-to-end encryption, spaces, threads, and responsive message browsing.";
      Categories = [ "Internet" ];
      License = crychic-unwrapped.meta.license.spdxId;
      WebSite = homepage;
      SourceCode = homepage;
      IssueTracker = "${homepage}/issues";
      AllowedAPKSigningKeys = apk.certificate;
    }
  );
  icon = runCommand "crychic-fdroid-icon.png" { nativeBuildInputs = [ librsvg ]; } ''
    rsvg-convert -w 512 -h 512 ${../../assets/logo/crychic.svg} -o "$out"
  '';
in
writeShellApplication {
  name = "fdroid-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    apksigner
    awscli2
    coreutils
    expired-builds
    fdroidserver
    gawk
    jdk21_headless
    jq
  ];
  runtimeEnv = {
    BRANCH = branch;
    BUILD_NUMBER = versionInfo.buildNumber;
    APP_ID = apk.appID;
    APK_NAME = "${apk.unwrapped.releasePrefix}.apk";
    # Where the release uploaded the signed APK.
    APK_SOURCE = if branch == "canary" then "canary/${version}" else "pkg/v${version}";
    FDROID_CONFIGS = configs;
    FDROID_METADATA = metadata;
    FDROID_ICON = icon;
  };
  text = builtins.readFile ../../scripts/release/fdroid-release;
}
