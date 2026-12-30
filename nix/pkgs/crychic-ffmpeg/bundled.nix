{
  lib,
  callPackage,
  pkgs,
  libopusAttrs ? _: { },
  openh264Attrs ? _: { },
  libvpxAttrs ? _: { },
  ffmpegArgs ? { },
}:

# crychic-ffmpeg for a package that carries it, built with pkgs' toolchain.
# The codec libraries link in statically, except libopus, which nsgo-media also
# loads itself: FFmpeg's own Opus decoder conceals no lost packet and clicks
# after DTX. The package ships FFmpeg's six libraries, libopus, and the licenses
# of what they hold.
let
  staticStdenv = pkgs.stdenvAdapters.makeStaticLibraries pkgs.stdenv;
  static = pkg: args: pkg.override ({ stdenv = staticStdenv; } // args);

  libopus = pkgs.libopus.overrideAttrs libopusAttrs;
  # Only dav1d's command-line tool uses xxhash.
  dav1d = static pkgs.dav1d { xxhash = null; };
  openh264 = (static pkgs.openh264 { }).overrideAttrs openh264Attrs;
  zlib = pkgs.zlib.override { shared = false; };
  libvpx =
    (pkgs.libvpx.overrideAttrs (old: {
      nativeBuildInputs = (old.nativeBuildInputs or [ ]) ++ [ pkgs.buildPackages.removeReferencesTo ];
      configureFlags = lib.remove "--enable-shared" old.configureFlags ++ [
        "--enable-static"
        "--disable-shared"
      ];
      # libvpx embeds its configure flags, --prefix among them.
      postConfigure = (old.postConfigure or "") + ''
        remove-references-to -t "$out" vpx_config.c
      '';
      # Neither MinGW nor Zig takes the -lpthread nixpkgs links libvpx with.
      env = old.env // {
        NIX_LDFLAGS = "";
      };
    })).overrideAttrs
      libvpxAttrs;

  ffmpeg = pkgs.callPackage ./package.nix {
    ffmpeg_9 = pkgs.ffmpeg_9.override (
      {
        inherit
          libopus
          dav1d
          openh264
          zlib
          ;
      }
      // ffmpegArgs
    );
    inherit libvpx;
  };
  # OpenH264 links in only where package.nix enables it.
  shipped = lib.filter (dep: lib.elem (lib.getLib dep) ffmpeg.libraries) [
    libopus
    dav1d
    openh264
    libvpx
    zlib
  ];
in
ffmpeg.overrideAttrs (
  finalAttrs: old: {
    configureFlags = old.configureFlags ++ [ "--pkg-config-flags=--static" ];
    postInstall =
      (old.postInstall or "")
      + (
        if pkgs.stdenv.hostPlatform.isWindows then
          "install -Dm755 -t $out/bin ${lib.getBin libopus}/bin/libopus-0.dll\n"
        else
          "cp -P --no-preserve=mode ${lib.getLib libopus}/lib/libopus.so.0* $lib/lib/\n"
      )
      + callPackage ./licenses.nix { } finalAttrs shipped;
  }
)
