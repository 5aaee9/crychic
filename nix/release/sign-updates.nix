{
  lib,
  writeShellApplication,
  coreutils,
  releaseFiles,
  crychic-unwrapped,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
in
writeShellApplication {
  name = "sign-updates";
  runtimeInputs = [
    coreutils
    crychic-unwrapped.nsgo
  ];
  derivationArgs.passthru = {
    artifacts = releaseFiles.updates;
  };
  runtimeEnv = {
    RELEASE_VERSION = version;
    BUILD_NUMBER = versionInfo.buildNumber;
    CHANNEL = versionInfo.channel;
    UPDATES = lib.concatMapStringsSep "\n" (a: "${a.target}=${a.file}") releaseFiles.updates;
  };
  text = builtins.readFile ../../scripts/release/sign-updates;
}
