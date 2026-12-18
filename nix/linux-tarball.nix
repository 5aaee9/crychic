{
  stdenvNoCC,
  pkgsBuildBuild,
  crychic-unwrapped,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-tarball";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = with pkgsBuildBuild; [
    gnutar
    gzip
  ];

  buildCommand = ''
    root=${finalAttrs.passthru.tarballRoot}
    ${(crychic-unwrapped.linuxFiles crychic-unwrapped.appID).install}

    mkdir $out
    TZ=UTC tar --sort=name \
      --mtime="@$SOURCE_DATE_EPOCH" \
      --owner=0 --group=0 --numeric-owner \
      -cf - "$root" | gzip -n > $out/crychic.tar.gz
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    tarballRoot = "crychic-${finalAttrs.version}-${stdenvNoCC.hostPlatform.parsed.kernel.name}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";
  };
})
