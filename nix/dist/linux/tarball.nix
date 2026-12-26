{
  stdenvNoCC,
  gnutar,
  gzip,
  crychic-unwrapped,
  crychic-ffmpeg-portable,
  portableFFmpeg,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-tarball";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    gnutar
    gzip
  ];
  allowedReferences = [ ];

  buildCommand = ''
    root=${finalAttrs.passthru.tarballRoot}
    ${(crychic-unwrapped.linuxFiles crychic-unwrapped.appID).install}
    ${portableFFmpeg.installBesideLinuxFiles "$root"}

    mkdir $out
    TZ=UTC tar --sort=name \
      --mtime="@$SOURCE_DATE_EPOCH" \
      --owner=0 --group=0 --numeric-owner \
      -cf - "$root" | gzip -n > $out/crychic.tar.gz
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    ffmpeg = crychic-ffmpeg-portable;
    tarballRoot = "crychic-${finalAttrs.version}-${stdenvNoCC.hostPlatform.parsed.kernel.name}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";
  };
})
