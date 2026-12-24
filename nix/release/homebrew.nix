{
  lib,
  writeShellApplication,
  coreutils,
  gh,
  gnugrep,
  gnused,
  jq,
  crychic-unwrapped,
  cask,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
in
writeShellApplication {
  name = "homebrew-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    coreutils
    gh
    gnugrep
    gnused
    jq
  ];
  runtimeEnv = {
    BRANCH = if versionInfo.channel == "" then "stable" else versionInfo.channel;
    CASK = cask;
    RELEASE_VERSION = version;
    BUILD_NUMBER = versionInfo.buildNumber;
  };
  text = builtins.readFile ../../scripts/release/homebrew-release;
}
