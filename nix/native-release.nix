{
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
  crychic-deb-x86_64-linux,
  crychic-deb-aarch64-linux,
  crychic-rpm-x86_64-linux,
  crychic-rpm-aarch64-linux,
  crychic-pacman-x86_64-linux,
  crychic-pacman-aarch64-linux,
}:
let
  inherit (crychic-unwrapped) versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
  sources = replaceVars ../assets/contrib/debian/crychic.sources.in { inherit branch; };
  repo = replaceVars ../assets/contrib/rpm/crychic.repo.in { inherit branch; };
  pacmanConf = replaceVars ../assets/contrib/arch/crychic.conf.in { inherit branch; };
  pkgFile = cpu: "crychic-${versionInfo.archVersion}-1-${cpu}.pkg.tar.gz";
in
writeShellApplication {
  name = "native-release";
  runtimeInputs = [
    awscli2
    apt
    coreutils
    createrepo_c
    gawk
    gnupg
    gzip
    pacman
    rpm
  ];
  text = ''
    [[ $# == 1 && $1 =~ ^(check|publish)$ ]] || exit 2
    branch=${branch}
    build=${versionInfo.buildNumber}
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    export HOME=$work GNUPGHOME=$work/gpg LC_ALL=C
    mkdir -m700 gpg
    if [[ $1 == check ]]; then
      key=test@example.invalid
      gpg --batch --passphrase "" --quick-gen-key "CI <$key>" ed25519 sign 1d
    else
      [[ $build != 0 ]] || { echo 'Cannot publish a development build' >&2; exit 1; }
      ${builtins.readFile ./import-signing-key.sh}
    fi
    mkdir -p apt/pool rpm/packages arch/x86_64 arch/aarch64
    cp ${sources} apt/crychic.sources
    cp ${repo} rpm/crychic.repo
    cp ${pacmanConf} arch/crychic.conf
    cp ${crychic-deb-x86_64-linux}/crychic.deb "apt/pool/crychic-$build-amd64.deb"
    cp ${crychic-deb-aarch64-linux}/crychic.deb "apt/pool/crychic-$build-arm64.deb"
    install -m644 ${crychic-rpm-x86_64-linux}/crychic.rpm "rpm/packages/crychic-$build.x86_64.rpm"
    install -m644 ${crychic-rpm-aarch64-linux}/crychic.rpm "rpm/packages/crychic-$build.aarch64.rpm"
    install -m644 ${crychic-pacman-x86_64-linux}/crychic.pkg.tar.gz arch/x86_64/${pkgFile "x86_64"}
    install -m644 ${crychic-pacman-aarch64-linux}/crychic.pkg.tar.gz arch/aarch64/${pkgFile "aarch64"}
    ${builtins.readFile ./native-release.sh}
  '';
}
