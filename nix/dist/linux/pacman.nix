{
  lib,
  stdenvNoCC,
  pkgsBuildBuild,
  crychic-unwrapped,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-pacman";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = with pkgsBuildBuild; [
    libarchive
  ];

  inherit (finalAttrs.passthru) pkginfo;

  buildCommand = ''
    mkdir -p root/usr
    tar -xzf ${finalAttrs.passthru.unwrapped.tarball}/crychic.tar.gz -C root/usr --strip-components=1
    cd root

    packager=$(sed -n 's/^Maintainer: //p' ${../../../assets/contrib/debian/control.in})
    size=$(du -sb usr | cut -f1)
    printf '%s\n' "$pkginfo" > .PKGINFO
    substituteInPlace .PKGINFO \
      --subst-var-by builddate "$SOURCE_DATE_EPOCH" \
      --subst-var-by packager "$packager" \
      --subst-var-by size "$size"

    find . -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
    owner=(--uid 0 --gid 0 --uname root --gname root)
    files=(.PKGINFO $(find usr | sort))
    LANG=C bsdtar -cnf - "''${owner[@]}" --format=mtree \
      --options='!all,use-set,type,uid,gid,mode,time,size,md5,sha256,link' \
      "''${files[@]}" | gzip -c -f -n > .MTREE
    touch -d "@$SOURCE_DATE_EPOCH" .MTREE

    mkdir $out
    LANG=C bsdtar -cnf - "''${owner[@]}" .MTREE "''${files[@]}" \
      | gzip -9 -n > $out/crychic.pkg.tar.gz
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    arch = stdenvNoCC.hostPlatform.parsed.cpu.name;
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
      ]
      ++ map (d: "depend = ${d}") finalAttrs.passthru.unwrapped.archDependencies.depends
      ++ map (d: "optdepend = ${d}") finalAttrs.passthru.unwrapped.archDependencies.optdepends
    );
  };
})
