{ sourceInfo }:

final: _prev: {
  crychic = final.callPackage ./crychic/package.nix { };
  crychic-unwrapped = final.callPackage ./crychic/unwrapped.nix { inherit sourceInfo; };
  crychic-app = final.callPackage ../dist/darwin/app.nix { };
  inherit (final.crychic-unwrapped) nsgo;

  libdmg-hfsplus = final.callPackage ./libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = final.callPackage ./appimage-type2-runtime/package.nix { };
}
