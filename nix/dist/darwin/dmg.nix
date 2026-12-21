{
  pkgsBuildBuild,
  crychic-app,
  libdmg-hfsplus,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-dmg";
  inherit (finalAttrs.passthru.app) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    libdmg-hfsplus
    pkgsBuildBuild.hfsprogs
    pkgsBuildBuild.libfaketime
    pkgsBuildBuild.librsvg
    pkgsBuildBuild.libtiff
    (pkgsBuildBuild.python3.withPackages (ps: [
      ps.ds-store
      ps.mac-alias
      ps.pillow
    ]))
  ];

  # Firefox's Linux DMG build: fill an HFS+ volume without mounting it.
  buildCommand = ''
    mkdir staging
    cp -r ${finalAttrs.passthru.app}/Applications/Crychic.app staging/
    chmod -R u+w,go-w staging
    ln -s /Applications staging/Applications

    # Finder picks the 72 or 144 dpi page by the screen's scale.
    mkdir -p background/.background
    for scale in 1 2; do
      rsvg-convert --zoom $scale ${../../../assets/contrib/macos/dmg-background.svg} -o $scale.png
      python3 -c 'import sys; from PIL import Image; dpi = 72 * int(sys.argv[1]); Image.open(sys.argv[1] + ".png").convert("RGB").save(sys.argv[1] + ".tiff", dpi=(dpi, dpi))' $scale
    done
    tiffcp -c lzw 1.tiff 2.tiff background/.background/background.tiff

    # The tools stamp the current time.
    export TZ=UTC
    reproducible() { faketime -f "$(date -d @$SOURCE_DATE_EPOCH '+%F %T')" "$@"; }

    # Room for HFS+ metadata; free space compresses away.
    truncate -s $(( 2 * $(du -sk staging | cut -f1) ))K volume.hfs
    reproducible mkfs.hfsplus -v Crychic volume.hfs

    # Replace the random volume ID in both volume headers.
    id=$(printf %s ${finalAttrs.passthru.app} | sha256sum | head -c 16 | sed 's/../\\x&/g')
    for header in 1024 $(( $(stat -c %s volume.hfs) - 1024 )); do
      printf "$id" | dd of=volume.hfs bs=1 seek=$(( header + 104 )) conv=notrunc status=none
    done

    reproducible hfsplus volume.hfs addall background
    python3 ${./dmg-layout.py} volume.hfs staging/.DS_Store
    reproducible hfsplus --symlinks clone_link volume.hfs addall staging
    mkdir $out
    reproducible dmg --compression zlib build volume.hfs $out/Crychic.dmg
  '';

  passthru.app = crychic-app;
})
