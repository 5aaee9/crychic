{
  lib,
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
  repositories,
  xbps,
  openssl,
  gnutar,
  xz,
}:
let
  inherit (crychic-unwrapped) versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
in
writeShellApplication {
  name = "native-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    awscli2
    apt
    coreutils
    createrepo_c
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
    APT_SOURCES = replaceVars ../../../assets/contrib/debian/crychic.sources.in { inherit branch; };
    RPM_REPO = replaceVars ../../../assets/contrib/rpm/crychic.repo.in { inherit branch; };
    PACMAN_CONF = replaceVars ../../../assets/contrib/arch/crychic.conf.in { inherit branch; };
    REPOSITORIES = repositories;
    DEB_AMD64 = "${distribution.x86_64-linux.deb}/crychic.deb";
    DEB_ARM64 = "${distribution.aarch64-linux.deb}/crychic.deb";
    RPM_X86_64 = "${distribution.x86_64-linux.rpm}/crychic.rpm";
    RPM_AARCH64 = "${distribution.aarch64-linux.rpm}/crychic.rpm";
    PACMAN_X86_64 = "${distribution.x86_64-linux.pacman}/crychic.pkg.tar.gz";
    PACMAN_AARCH64 = "${distribution.aarch64-linux.pacman}/crychic.pkg.tar.gz";
    IMPORT_SIGNING_KEY = "${../import-signing-key.sh}";
    BUILD_INDEXES = "${./indexes.sh}";
    PUBLISH_REPOSITORIES = "${./publish.sh}";
  };
  text = builtins.readFile ../../../scripts/release/native-release;
}
