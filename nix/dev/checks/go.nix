{
  lib,
  stdenvNoCC,
  go_latest,
  crychic-unwrapped,
  crychic-ffmpeg,
  crychic-tinyasr,
}:
{
  name,
  nativeBuildInputs ? [ ],
  checkCommand,
}:
stdenvNoCC.mkDerivation {
  inherit name;
  src = crychic-unwrapped.moduleSrc;

  nativeBuildInputs = [ go_latest ] ++ nativeBuildInputs;
  env = {
    CGO_ENABLED = "0";
    GO_TAGS = lib.concatStringsSep "," crychic-unwrapped.tags;
    # Media tests load FFmpeg as the app does.
    NSGO_MEDIA_FFMPEG = "${lib.getLib crychic-ffmpeg}/lib";
    CRYCHIC_TINYASR = "${lib.getLib crychic-tinyasr}/lib";
  };

  buildPhase = ''
    runHook preBuild
    ln -s ${crychic-unwrapped.goModules} vendor
    export HOME="$TMPDIR"
    export GOCACHE="$TMPDIR/go-cache"
    (cd cmd/crychic && ${lib.getExe crychic-unwrapped.nsgo} i18n)
    ${checkCommand}
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    mkdir $out
    runHook postInstall
  '';

  dontFixup = true;
}
