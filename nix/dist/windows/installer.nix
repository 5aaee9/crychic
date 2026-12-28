{
  stdenvNoCC,
  yq-go,
  crychic-unwrapped,
  crychic-ffmpeg,
  crychic-tinyasr,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-setup";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;
  dontUnpack = true;

  nativeBuildInputs = [
    finalAttrs.passthru.unwrapped.go
    yq-go
    finalAttrs.passthru.unwrapped.nsgo
  ];

  allowedReferences = [ ];

  # nsgo runs go build for the installer; link it without a C toolchain.
  env.GO_EXTLINK_ENABLED = "0";

  buildCommand = ''
    mkdir -p payload "$out"
    install -m644 ${finalAttrs.passthru.unwrapped}/bin/crychic.exe payload/crychic.exe
    install -m644 ${../../../LICENSE} payload/LICENSE
    install -m644 ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      payload/THIRD_PARTY_NOTICES.txt
    # nsgo-media loads FFmpeg from the executable's directory.
    install -m644 -t payload ${crychic-ffmpeg.out}/bin/*.dll
    cp -r ${crychic-ffmpeg.out}/share/licenses/crychic-ffmpeg payload/ffmpeg-licenses
    install -m644 -t payload ${crychic-tinyasr.out}/bin/*.dll
    cp -r ${crychic-tinyasr.out}/share/licenses/crychic-tinyasr payload/tinyasr-licenses

    # The .ico is generated, so the nsgo.yaml in the source tree cannot name it.
    cp -r --no-preserve=mode ${finalAttrs.passthru.unwrapped.nsgoConfig} config
    icon=${finalAttrs.passthru.unwrapped.windowsResources.icon} yq -i '
      .windows.installer_icon = strenv(icon) |
      .windows.uninstaller_icon = strenv(icon)
    ' config/cmd/crychic/nsgo.yaml

    export HOME="$TMPDIR"
    export GOCACHE="$TMPDIR/go-cache"
    export GOPROXY=off
    export GOTOOLCHAIN=local

    nsgo package \
      -target ${finalAttrs.passthru.target} \
      -from payload \
      -exe crychic.exe \
      -version ${finalAttrs.version} \
      -o "$out/crychic-setup.exe" \
      config/cmd/crychic
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    ffmpeg = crychic-ffmpeg;
    tinyasr = crychic-tinyasr;
    target = "windows_${if stdenvNoCC.hostPlatform.isAarch64 then "arm64" else "x64"}";
  };
})
