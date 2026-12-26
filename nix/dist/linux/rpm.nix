{
  stdenvNoCC,
  runCommand,
  rpm,
  dpkg,
  crychic-unwrapped,
  deb,
}:
let
  target = stdenvNoCC.hostPlatform.parsed.cpu.name;
in
runCommand "crychic-${crychic-unwrapped.version}-rpm"
  {
    nativeBuildInputs = [
      rpm
      dpkg
    ];
    allowedReferences = [ ];
  }
  ''
    export HOME=$PWD
    substitute ${../../../assets/contrib/rpm/crychic.spec.in} crychic.spec \
      --subst-var-by version ${crychic-unwrapped.versionInfo.debianVersion} \
      --subst-var-by description "${crychic-unwrapped.meta.description}" \
      --subst-var-by deb ${deb}
    rpmbuild --define "_dbpath $PWD/db" --define "_tmppath $TMPDIR" --define "_rpmformat 4" --define "_binary_payload w6.xzdio" --define "_topdir $PWD" --target ${target} -bb crychic.spec
    install -Dm644 RPMS/${target}/*.rpm "$out/crychic.rpm"
  ''
