{
  lib,
  stdenvNoCC,
  dpkg,
  crychic-unwrapped,
  crychic-ffmpeg-portable,
  portableFFmpeg,
  crychic-tinyasr-portable,
  portableTinyASR,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-deb";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [ dpkg ];
  allowedReferences = [ ];

  buildCommand = ''
    root=crychic
    install -Dm755 ${lib.getExe finalAttrs.passthru.unwrapped} $root/opt/crychic/crychic
    ${portableFFmpeg.install {
      dir = "$root/opt/crychic";
      licenses = "$root/usr/share/doc/crychic/ffmpeg";
    }}
    ${portableTinyASR.install {
      dir = "$root/opt/crychic";
      licenses = "$root/usr/share/doc/crychic/tinyasr";
    }}
    mkdir -p $root/usr/bin
    ln -s /opt/crychic/crychic $root/usr/bin/crychic
    install -Dm644 -t $root/usr/share/applications \
      ${finalAttrs.passthru.unwrapped.desktopItem}/share/applications/*.desktop
    install -Dm644 -t $root/usr/share/metainfo \
      ${finalAttrs.passthru.unwrapped.metainfo}/share/metainfo/*.metainfo.xml
    install -Dm644 ${../../../assets/logo/linux/hicolor/scalable/apps/crychic.svg} \
      $root/usr/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg
    install -Dm644 ${../../../assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg} \
      $root/usr/share/icons/hicolor/symbolic/apps/${finalAttrs.passthru.unwrapped.appID}-symbolic.svg

    install -d $root/usr/share/doc/crychic
    cat ${../../../LICENSE} ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      > $root/usr/share/doc/crychic/copyright

    mkdir $root/DEBIAN
    (cd $root && find opt usr -type f -exec md5sum {} + | sort -k 2 > DEBIAN/md5sums)
    # Debian and Go name these architectures alike.
    substitute ${../../../assets/contrib/debian/control.in} $root/DEBIAN/control \
      --subst-var-by version ${finalAttrs.passthru.unwrapped.versionInfo.debianVersion} \
      --subst-var-by architecture ${stdenvNoCC.hostPlatform.go.GOARCH} \
      --subst-var-by installedSize $(du -sk --exclude=DEBIAN $root | cut -f1) \
      --subst-var-by description "${finalAttrs.passthru.unwrapped.meta.description}"

    mkdir $out
    dpkg-deb --root-owner-group --build $root $out/crychic.deb
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    ffmpeg = crychic-ffmpeg-portable;
    tinyasr = crychic-tinyasr-portable;
  };
})
