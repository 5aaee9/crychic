{
  lib,
  writeShellApplication,
  awscli2,
  coreutils,
  findutils,
  flatpak,
  gawk,
  gnupg,
  gnutar,
  ostree,
  publish-flatpak,
  crychic-unwrapped,
  distribution,
}:
let
  inherit (crychic-unwrapped) versionInfo metainfoID;
in
writeShellApplication {
  name = "flatpak-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    awscli2
    coreutils
    findutils
    flatpak
    gawk
    gnupg
    gnutar
    ostree
    publish-flatpak
  ];
  runtimeEnv = {
    APP_ID = metainfoID;
    BRANCH = if versionInfo.channel == "" then "stable" else versionInfo.channel;
    BUILD_NUMBER = versionInfo.buildNumber;
    FLATPAK_X86_64 = distribution.x86_64-linux.flatpak;
    FLATPAK_AARCH64 = distribution.aarch64-linux.flatpak;
    IMPORT_SIGNING_KEY = "${../../../scripts/release/import-signing-key.sh}";
  };
  text = builtins.readFile ../../../scripts/release/flatpak-release;
}
