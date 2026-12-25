{
  stdenvNoCC,
  callPackage,
  pkgsCross,
  lib,
}:

# crychic-ffmpeg for Windows, whose DLLs the installer puts beside
# crychic.exe. nixpkgs' Windows targets use MSVC, whose SDK is unfree, so
# llvm-mingw builds FFmpeg; the Go executable links none of it and loads the
# DLLs at run time.
let
  pkgs =
    if stdenvNoCC.hostPlatform.isAarch64 then
      pkgsCross.mingw-ucrt-aarch64
    else
      pkgsCross.mingw-ucrt-x86_64-llvm;
in
(callPackage ./bundled.nix {
  inherit pkgs;
  libopusAttrs = old: {
    # Opus detects ARM CPU features only on Linux, Android and Apple; every
    # Windows on ARM CPU has NEON, which it then presumes.
    mesonFlags = old.mesonFlags ++ lib.optional pkgs.stdenv.hostPlatform.isAarch64 "-Drtcd=disabled";
  };
  libvpxAttrs = old: {
    patches = (old.patches or [ ]) ++ [ ./libvpx-win32-errno.patch ];
    # libvpx names its Windows targets win64.
    configureFlags = map (
      flag:
      if lib.hasPrefix "--target=" flag then
        lib.replaceStrings [ "-windows-" ] [ "-win64-" ] flag
      else
        flag
    ) old.configureFlags;
  };
}).overrideAttrs
  (old: {
    configureFlags = old.configureFlags ++ [
      # The only C++ in the libraries, a screen capture source, which would
      # bring libc++'s DLLs.
      "--disable-filter=gfxcapture"
      # llvm-windres preprocesses with an unwrapped clang, which finds no
      # MinGW headers, and gives a custom preprocessor none of its own flags.
      "--windres=${pkgs.stdenv.cc.targetPrefix}windres --preprocessor=${pkgs.stdenv.cc.targetPrefix}cc --preprocessor-arg=-E --preprocessor-arg=-xc --preprocessor-arg=-DRC_INVOKED"
    ];
    meta = old.meta // {
      description = "FFmpeg 9 DLLs for nsgo-media on Windows";
      # nixpkgs marks FFmpeg broken on 64-bit MinGW without a reason, and this
      # configuration builds.
      broken = false;
    };
  })
