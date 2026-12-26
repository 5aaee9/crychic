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
  withHardcodedTables = true;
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
    # MediaCodec decodes and encodes on Android's hardware. An nsgo app's Go
    # process runs apart from the Java VM, so FFmpeg reaches it through the
    # NDK's AMediaCodec; configure takes MediaCodec only with JNI, and an
    # Android target only by its own name.
    configureFlags =
      if stdenv.hostPlatform.isAndroid then
        map (f: if f == "--target_os=linux" then "--target_os=android" else f) old.configureFlags
        ++ [
          "--enable-jni"
          "--enable-mediacodec"
        ]
      else
        old.configureFlags;
  })
