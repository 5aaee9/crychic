{
  lib,
  stdenvNoCC,
  libarchive,
  zstd,
  crychic-unwrapped,
  tarball,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-pacman";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    libarchive
    zstd
  ];
  allowedReferences = [ ];

  inherit (finalAttrs.passthru) pkginfo;

  buildCommand = ''
    mkdir -p root/usr
    tar -xzf ${tarball}/crychic.tar.gz -C root/usr --strip-components=1
    # As in the deb, keep the executable and its private libraries together.
    mkdir root/opt
    mv root/usr/lib/crychic root/opt/crychic
    rmdir root/usr/lib
    ln -sfn /opt/crychic/crychic root/usr/bin/crychic
    cd root

    packager=$(sed -n 's/^Maintainer: //p' ${../../../assets/contrib/debian/control.in})
    size=$(du -sbc opt usr | tail -n1 | cut -f1)
    printf '%s\n' "$pkginfo" > .PKGINFO
    substituteInPlace .PKGINFO \
      --subst-var-by builddate "$SOURCE_DATE_EPOCH" \
      --subst-var-by packager "$packager" \
      --subst-var-by size "$size"

    find . -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
    owner=(--uid 0 --gid 0 --uname root --gname root)
    files=(.PKGINFO $(find opt usr | sort))
    LANG=C bsdtar -cnf - "''${owner[@]}" --format=mtree \
      --options='!all,use-set,type,uid,gid,mode,time,size,md5,sha256,link' \
      "''${files[@]}" | gzip -c -f -n > .MTREE
    touch -d "@$SOURCE_DATE_EPOCH" .MTREE

    mkdir $out
    LANG=C bsdtar -cnf - "''${owner[@]}" .MTREE "''${files[@]}" \
      | zstd -19 -T4 -q > $out/crychic.pkg.tar.zst
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    arch = stdenvNoCC.hostPlatform.parsed.cpu.name;
    archDependencies = {
      depends = [
        "cairo"
        "fontconfig"
        "glib2"
        "gtk4>=4.14"
        "hicolor-icon-theme"
        "libdrm"
        "libepoxy"
        "libglvnd"
        "libva>=2.21"
        "pango"
      ];

      optdepends = [
        "alsa-lib: audio output"
        "glycin: sandboxed image decoding"
        "gst-plugin-pipewire: screen sharing, camera access and QR scanning"
        "gst-plugins-bad: echo cancellation and noise suppression in calls"
        "gst-plugins-base: audio and video capture"
        "gst-plugins-good: PulseAudio and V4L2 capture"
        "gstreamer: calls and screen sharing"
        "icu: select Chinese and Japanese text word by word"
        "opus: native Opus encoding and decoding"
        "org.freedesktop.secrets: store login credentials in the system keyring"
        "xdg-desktop-portal: native file chooser and system settings integration"
      ];
    };

    # The updater installs the next release through pacman only for a package
    # carrying xdata nsgo-channel=direct, which AUR builds of the same files lack.
    pkginfo = lib.concatStringsSep "\n" (
      [
        "pkgname = crychic"
        "pkgbase = crychic"
        "xdata = pkgtype=pkg"
        "xdata = nsgo-channel=direct"
        "pkgver = ${finalAttrs.passthru.unwrapped.versionInfo.archVersion}-1"
        "pkgdesc = ${finalAttrs.passthru.unwrapped.meta.description}"
        "url = https://github.com/crychic-dev/crychic"
        "builddate = @builddate@"
        "packager = @packager@"
        "size = @size@"
        "arch = ${finalAttrs.passthru.arch}"
        "license = AGPL-3.0-or-later"
        "license = GPL-3.0-or-later"
        "license = LGPL-2.1-or-later"
      ]
      ++ map (d: "depend = ${d}") finalAttrs.passthru.archDependencies.depends
      ++ map (d: "optdepend = ${d}") finalAttrs.passthru.archDependencies.optdepends
    );
  };
})
