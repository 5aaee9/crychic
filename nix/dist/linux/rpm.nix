{
  runCommand,
  rpm,
  dpkg,
  unwrapped,
}:
let
  target = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
in
runCommand "crychic-${unwrapped.version}-rpm"
  {
    nativeBuildInputs = [
      rpm
      dpkg
    ];
  }
  ''
    export HOME=$PWD
    substitute ${../../../assets/contrib/rpm/crychic.spec.in} crychic.spec \
      --subst-var-by version ${unwrapped.versionInfo.debianVersion} \
      --subst-var-by description "${unwrapped.meta.description}" \
      --subst-var-by deb ${unwrapped.deb}
    rpmbuild --define "_dbpath $PWD/db" --define "_tmppath $TMPDIR" --define "_rpmformat 4" --define "_topdir $PWD" --target ${target} -bb crychic.spec
    install -Dm644 RPMS/${target}/*.rpm "$out/crychic.rpm"
  ''
