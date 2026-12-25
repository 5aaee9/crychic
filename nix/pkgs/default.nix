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

  libdmg-hfsplus = final.callPackage ./libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = final.callPackage ./appimage-type2-runtime/package.nix { };
}
