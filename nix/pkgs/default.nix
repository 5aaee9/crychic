{ sourceInfo }:

final: prev: {
  crychic = final.callPackage ./crychic/package.nix { };
  crychic-unwrapped = final.callPackage ./crychic/unwrapped.nix { inherit sourceInfo; };
  crychic-app = final.callPackage ../dist/darwin/app.nix { };
  inherit (final.crychic-unwrapped) nsgo;
  crychic-ffmpeg =
    if final.stdenv.hostPlatform.isDarwin then
      final.callPackage ./crychic-ffmpeg/darwin.nix { }
    else if final.stdenv.hostPlatform.isWindows then
      final.callPackage ./crychic-ffmpeg/windows.nix { }
    else
      final.callPackage ./crychic-ffmpeg/package.nix { };
  crychic-ffmpeg-portable = final.callPackage ./crychic-ffmpeg/portable.nix { };
  crychic-tinyasr =
    if final.stdenv.hostPlatform.isDarwin then
      final.callPackage ./crychic-tinyasr/darwin.nix { }
    else if final.stdenv.hostPlatform.isWindows then
      final.callPackage ./crychic-tinyasr/windows.nix { }
    else if final.stdenv.hostPlatform.isAndroid then
      final.callPackage ./crychic-tinyasr/android.nix { }
    else
      final.callPackage ./crychic-tinyasr/package.nix { };
  crychic-tinyasr-portable = final.callPackage ./crychic-tinyasr/portable.nix { };
  iphoneos-sdk = final.callPackage ./iphoneos-sdk/package.nix { };

  # image-webp 0.2.4 in glycin 2.2.3 corrupts animated WebP after background
  # disposal before an opaque lossy frame (image-rs/image-webp#178, fixed in
  # 0.2.5). Drop once nixpkgs' glycin-loaders ships image-webp >= 0.2.5.
  glycin-loaders =
    let
      patch = ./glycin-loaders/image-webp-0.2.5.patch;
    in
    prev.glycin-loaders.overrideAttrs (old: {
      patches = (old.patches or [ ]) ++ [ patch ];
      cargoDeps = final.rustPlatform.fetchCargoVendor {
        inherit (old) pname version src;
        patches = (old.patches or [ ]) ++ [ patch ];
        hash = "sha256-yy34bj3RJIgJoEU2gj5b4I662hpMrp/bq0UpapP8pts=";
      };
    });

  # valgrind 3.28.0's configure aborts when cross compiling (KDE bug 527723,
  # fixed upstream in 74e91f2). Only cross builds take the patch, so native
  # builds keep the cached package. Drop once nixpkgs' valgrind ships the fix.
  valgrind =
    if final.stdenv.buildPlatform.canExecute final.stdenv.hostPlatform then
      prev.valgrind
    else
      prev.valgrind.overrideAttrs (old: {
        patches = old.patches ++ [
          (final.fetchpatch {
            name = "valgrind-cross-compile-probes.patch";
            url = "https://sourceware.org/git/?p=valgrind.git;a=patch;h=74e91f2970fc90a76f616c679a81b98e1f303257";
            excludes = [ "NEWS" ];
            hash = "sha256-ESIF3kvjtBKT21IY5u9P25oS18gj/Hvw3ZY+SUDWC8s=";
          })
        ];
      });

  cargoBuildStdHook = final.callPackage ./cargo-build-std-hook/package.nix { };
  checkGlibcFloorHook = final.callPackage ./check-glibc-floor-hook/package.nix { };
  renderSvgIcons = final.callPackage ./render-svg-icons/package.nix { };
  libdmg-hfsplus = final.callPackage ./libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = final.callPackage ./appimage-type2-runtime/package.nix { };
}
