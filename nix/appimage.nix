{
  fetchurl,
  runCommand,
  squashfsTools,
  unwrapped,
}:
let
  inherit (unwrapped) appID;
  arch = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
  runtime = fetchurl {
    url = "https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-${arch}";
    hash =
      {
        x86_64 = "sha256-L8qLRDySUQ8Ug6iD9gBhrQm0a5eLJjHIB82HOkfsJg0=";
        aarch64 = "sha256-AMvfz5F8xsD/bTNH1Z4Moff0Wm3xpCig1tinhmTYdEQ=";
      }
      .${arch};
  };
in
runCommand "${unwrapped.releasePrefix}.AppImage"
  {
    nativeBuildInputs = [ squashfsTools ];
    allowedReferences = [ ];
  }
  ''
    root=AppDir/usr
    ${(unwrapped.linuxFiles appID).install}
    ln -s usr/bin/crychic AppDir/AppRun
    ln -s usr/share/applications/${appID}.desktop AppDir/${appID}.desktop
    ln -s usr/share/icons/hicolor/scalable/apps/${appID}.svg AppDir/${appID}.svg
    ln -s ${appID}.svg AppDir/.DirIcon

    # nsgo verifies gzip SquashFS and looks up the release by the running app ID.
    meta="$root/share/metainfo/${appID}.metainfo.xml"
    mv "$root/share/metainfo/${unwrapped.metainfoID}.metainfo.xml" "$meta"
    substituteInPlace "$meta" \
      --replace-fail '<id>${unwrapped.metainfoID}</id>' '<id>${appID}</id>' \
      --replace-fail '</component>' '<releases><release version="${unwrapped.version}"/></releases></component>'
    mksquashfs AppDir app.squashfs -noappend -all-root -comp gzip -no-progress
    mkdir "$out"
    cat ${runtime} app.squashfs > "$out/crychic.AppImage"
    chmod +x "$out/crychic.AppImage"
  ''
