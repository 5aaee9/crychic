{
  stdenvNoCC,
  runCommand,
  replaceVars,
  llvm,
  renderSvgIcons,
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
    let
      # nsgo's icon sizes.
      icons = renderSvgIcons {
        name = "crychic-windows-icons";
        svg = ../../../assets/logo/windows/crychic.svg;
        sizes = [
          16
          20
          24
          32
          40
          48
          64
          256
        ];
      };
    in
    runCommand "crychic.ico" { nativeBuildInputs = [ icoutils ]; } ''
      # Windows takes PNG only at 256.
      icotool -c -o $out ${icons}/{16,20,24,32,40,48,64}.png -r ${icons}/256.png
    '';
})
