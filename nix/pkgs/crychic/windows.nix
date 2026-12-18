{
  stdenvNoCC,
  runCommand,
  replaceVars,
  llvm,
  librsvg,
  icoutils,
  versionInfo,
  target,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "crychic-windows-resources";
  nativeBuildInputs = [ llvm ];
  rc = replaceVars ../../../assets/contrib/windows/crychic.rc.in {
    inherit (versionInfo) version;
    versionParts = versionInfo.windowsVersion;
  };
  buildCommand = ''
    ln -s ${finalAttrs.passthru.icon} crychic.ico
    llvm-windres --no-preprocess --target=${target} \
      -O coff "$rc" $out
  '';

  passthru.icon =
    runCommand "crychic.ico"
      {
        nativeBuildInputs = [
          librsvg
          icoutils
        ];
      }
      ''
        # nsgo's icon sizes; Windows takes PNG only at 256.
        for size in 16 20 24 32 40 48 64 256; do
          rsvg-convert -w $size -h $size ${../../../assets/logo/windows/crychic.svg} -o icon-$size.png
        done
        icotool -c -o $out icon-{16,20,24,32,40,48,64}.png -r icon-256.png
      '';
})
