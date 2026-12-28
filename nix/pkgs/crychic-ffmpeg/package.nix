{
  lib,
  stdenv,
  ffmpeg_9,
  libvpx,
}:

# FFmpeg 9 for nsgo-media, which loads it at run time: LGPL components only,
# no network protocols (every source reaches it through Go), and only the
# external libraries Crychic's media needs.
(ffmpeg_9.override {
  withHeadlessDeps = false;
  withSmallDeps = false;
  withGPL = false;
  withNetwork = false;
  withHardcodedTables = false;
  withSafeBitstreamReader = true;
  withPixelutils = true;

  # Opus for calls and voice messages, libvpx's VP8 and VP9 encoders for
  # calls, dav1d for AV1, and OpenH264 where no hardware encodes H.264.
  withOpus = true;
  withVpx = true;
  # Bionic has pthreads in libc, so the -lpthread nixpkgs links libvpx with
  # fails its link checks.
  libvpx =
    if stdenv.hostPlatform.isAndroid then
      libvpx.overrideAttrs (old: {
        env = old.env // {
          NIX_LDFLAGS = "";
        };
      })
    else
      libvpx;
  withDav1d = true;
  # VideoToolbox and Media Foundation encode H.264 on every Mac and Windows
  # PC, where nsgo-media uses no OpenH264.
  withOpenh264 = !stdenv.hostPlatform.isDarwin && !stdenv.hostPlatform.isWindows;
  withZlib = true;

  withVaapi = stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid;
  withDrm = stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid;
  withNvcodec =
    (stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid) || stdenv.hostPlatform.isWindows;
  withNvdec =
    (stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid) || stdenv.hostPlatform.isWindows;
  withNvenc =
    (stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid) || stdenv.hostPlatform.isWindows;

  # The libraries nsgo-media loads.
  buildAvutil = true;
  buildSwresample = true;
  buildSwscale = true;
  buildAvcodec = true;
  buildAvformat = true;
  buildAvfilter = true;
  buildAvdevice = false;
  buildFfmpeg = false;
  buildFfplay = false;
  buildFfprobe = false;
}).overrideAttrs
  (old: {
    pname = "crychic-ffmpeg";
    # The libraries FFmpeg's link against, for packages that bundle it.
    passthru = old.passthru // {
      libraries = map lib.getLib old.buildInputs;
    };
    # make check builds tools that need libavdevice.
    doCheck = false;
    # The H.264 and HEVC MediaCodec decoders parse extradata that a raw
    # Annex B stream does not have, and HEVC's hands NULL to bytestream2_init,
    # whose assertion aborts the process.
    patches =
      (old.patches or [ ])
      ++ lib.optionals stdenv.hostPlatform.isAndroid [ ./mediacodec-annexb-without-extradata.patch ];
    # Trim encoders, muxers, filters, devices, protocols, and duplicate external
    # decoders to what nsgo-media and Crychic use, keeping all decoders, parsers,
    # and demuxers for playback compatibility.
    # MediaCodec decodes and encodes on Android's hardware. An nsgo app's Go
    # process runs apart from the Java VM, so FFmpeg reaches it through the
    # NDK's AMediaCodec; configure takes MediaCodec only with JNI, and an
    # Android target only by its own name.
    configureFlags =
      let
        isDesktopLinux = stdenv.hostPlatform.isLinux && !stdenv.hostPlatform.isAndroid;
        encoders = [
          "aac"
          "libopus"
          "libvpx_vp8"
          "libvpx_vp9"
        ]
        ++ lib.optionals (!stdenv.hostPlatform.isDarwin && !stdenv.hostPlatform.isWindows) [
          "libopenh264"
        ]
        ++ lib.optionals isDesktopLinux [
          "h264_vaapi"
          "hevc_vaapi"
          "av1_vaapi"
          "vp8_vaapi"
          "vp9_vaapi"
          "h264_nvenc"
          "hevc_nvenc"
          "av1_nvenc"
        ]
        ++ lib.optionals stdenv.hostPlatform.isWindows [
          "h264_mf"
          "hevc_mf"
          "av1_mf"
          "h264_nvenc"
          "hevc_nvenc"
          "av1_nvenc"
        ]
        ++ lib.optionals stdenv.hostPlatform.isDarwin [
          "h264_videotoolbox"
          "hevc_videotoolbox"
        ]
        ++ lib.optionals stdenv.hostPlatform.isAndroid [
          "h264_mediacodec"
          "hevc_mediacodec"
          "vp8_mediacodec"
          "vp9_mediacodec"
          "av1_mediacodec"
        ];
        baseFlags =
          if stdenv.hostPlatform.isAndroid then
            map (f: if f == "--target_os=linux" then "--target_os=android" else f) old.configureFlags
            ++ [
              "--enable-jni"
              "--enable-mediacodec"
            ]
          else
            old.configureFlags;
      in
      baseFlags
      ++ [
        "--disable-devices"
        "--disable-protocols"
        "--enable-protocol=file"
        "--disable-encoders"
        "--enable-encoder=${lib.concatStringsSep "," encoders}"
        "--disable-decoder=libvpx_vp8,libvpx_vp9,libopus,libopenh264"
        "--disable-muxers"
        "--enable-muxer=spdif,mov,mp4,ipod,webm,matroska,ogg,adts"
        "--disable-filters"
        "--enable-filter=abuffer,abuffersink,atempo,aformat,aresample,anull"
      ];
  })
