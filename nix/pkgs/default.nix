{ pkgs, sourceInfo }:

pkgs.lib.makeScope pkgs.newScope (self: {
  crychic = self.callPackage ./crychic/package.nix { };
  crychic-unwrapped = self.callPackage ./crychic/unwrapped.nix { inherit sourceInfo; };
  crychic-app = self.callPackage ../dist/darwin/app.nix { };
  inherit (self.crychic-unwrapped) nsgo;

  libdmg-hfsplus = self.callPackage ./libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = self.callPackage ./appimage-type2-runtime/package.nix { };
})
