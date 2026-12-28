{
  lib,
  linkFarm,
  writeShellApplication,
  replaceVars,
  awscli2,
  apt,
  coreutils,
  createrepo_c,
  gawk,
  gnupg,
  gzip,
  pacman,
  rpm,
  crychic-unwrapped,
  distribution,
  expired-builds,
  repositories,
  xbps,
  openssl,
  gnutar,
  xz,
}:
let
  inherit (crychic-unwrapped) versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
  repoConfigs = linkFarm "crychic-repo-configs" (
    lib.concatMap
      (b: [
        {
          name = "${b}/crychic.sources";
          path = replaceVars ../../../assets/contrib/debian/crychic.sources.in { branch = b; };
        }
        {
          name = "${b}/crychic.repo";
          path = replaceVars ../../../assets/contrib/rpm/crychic.repo.in { branch = b; };
        }
        {
          name = "${b}/crychic.conf";
          path = replaceVars ../../../assets/contrib/arch/crychic.conf.in { branch = b; };
        }
      ])
      [
        "stable"
        "beta"
        "canary"
      ]
  );
in
writeShellApplication {
  name = "native-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    awscli2
    apt
    coreutils
    createrepo_c
    expired-builds
    gawk
    gnupg
    gzip
    pacman
    xbps
    openssl
    gnutar
    xz
    rpm
  ];
  runtimeEnv = {
    BRANCH = branch;
    BUILD_NUMBER = versionInfo.buildNumber;
    ARCH_VERSION = versionInfo.archVersion;
    REPO_CONFIGS = repoConfigs;
    REPOSITORIES = repositories;
    DEB_AMD64 = "${distribution.x86_64-linux.deb}/crychic.deb";
    DEB_ARM64 = "${distribution.aarch64-linux.deb}/crychic.deb";
    RPM_X86_64 = "${distribution.x86_64-linux.rpm}/crychic.rpm";
    RPM_AARCH64 = "${distribution.aarch64-linux.rpm}/crychic.rpm";
    PACMAN_X86_64 = "${distribution.x86_64-linux.pacman}/crychic.pkg.tar.zst";
    PACMAN_AARCH64 = "${distribution.aarch64-linux.pacman}/crychic.pkg.tar.zst";
    IMPORT_SIGNING_KEY = "${../../../scripts/release/import-signing-key.sh}";
  };
  text = builtins.readFile ../../../scripts/release/native-release;
}
