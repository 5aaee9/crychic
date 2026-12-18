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
  sources = replaceVars ../../../assets/contrib/debian/crychic.sources.in { inherit branch; };
  repo = replaceVars ../../../assets/contrib/rpm/crychic.repo.in { inherit branch; };
  pacmanConf = replaceVars ../../../assets/contrib/arch/crychic.conf.in { inherit branch; };
  pkgFile = cpu: "crychic-${versionInfo.archVersion}-1-${cpu}.pkg.tar.gz";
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
  text = ''
    if [[ $# == 1 && $1 == --print-path ]]; then
      echo "$0"
      exit 0
    fi
    [[ $# == 1 && $1 == publish ]] || exit 2
    branch=${branch}
    build=${versionInfo.buildNumber}
    export -n XBPS_PRIVATE_KEY
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    export HOME=$work GNUPGHOME=$work/gpg LC_ALL=C
    mkdir -m700 gpg
    [[ $build != 0 ]] || { echo 'Cannot publish a development build' >&2; exit 1; }
    ${builtins.readFile ../import-signing-key.sh}
    mkdir -p apt/pool rpm/packages arch/x86_64 arch/aarch64
    cp ${sources} apt/crychic.sources
    cp ${repo} rpm/crychic.repo
    cp ${pacmanConf} arch/crychic.conf
    cp ${distribution.x86_64-linux.deb}/crychic.deb "apt/pool/crychic-$build-amd64.deb"
    cp ${distribution.aarch64-linux.deb}/crychic.deb "apt/pool/crychic-$build-arm64.deb"
    install -m644 ${distribution.x86_64-linux.rpm}/crychic.rpm "rpm/packages/crychic-$build.x86_64.rpm"
    install -m644 ${distribution.aarch64-linux.rpm}/crychic.rpm "rpm/packages/crychic-$build.aarch64.rpm"
    install -m644 ${distribution.x86_64-linux.pacman}/crychic.pkg.tar.gz arch/x86_64/${pkgFile "x86_64"}
    install -m644 ${distribution.aarch64-linux.pacman}/crychic.pkg.tar.gz arch/aarch64/${pkgFile "aarch64"}
    mkdir scoop slackware xbps
    cp ${repositories}/crychic.json scoop/
    ${lib.optionalString (branch == "canary") "cp ${repositories}/*.exe scoop/"}
    cp ${repositories}/*.xbps xbps/
    cp ${repositories}/*.txz slackware/
    if [[ -n ''${XBPS_PRIVATE_KEY:-} ]]; then
      (umask 077; printf '%s\n' "$XBPS_PRIVATE_KEY" >xbps.pem)
    fi
    unset XBPS_PRIVATE_KEY
    ${builtins.readFile ./indexes.sh}
    ${builtins.readFile ./publish.sh}
  '';
}
