{
  pkgs,
  packages,
  distribution,
}:

pkgs.lib.makeScope pkgs.newScope (self: {
  inherit (packages.crychic-unwrapped) nsgo;
  nilaway = self.callPackage ./pkgs/nilaway/package.nix {
    inherit (packages.crychic-unwrapped) goModules;
  };
  libdmg-hfsplus = self.callPackage ./pkgs/libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = self.callPackage ./pkgs/appimage-type2-runtime/package.nix { };

  native-release = self.callPackage ./native-release.nix {
    inherit (packages)
      crychic-unwrapped
      crychic-deb-x86_64-linux
      crychic-deb-aarch64-linux
      crychic-rpm-x86_64-linux
      crychic-rpm-aarch64-linux
      crychic-pacman-x86_64-linux
      crychic-pacman-aarch64-linux
      ;
  };
  publish-flatpak = self.callPackage ./publish-flatpak.nix { };
  flatpak-release = self.callPackage ./flatpak-release.nix {
    inherit (packages)
      crychic-unwrapped
      crychic-flatpak-x86_64-linux
      crychic-flatpak-aarch64-linux
      ;
  };
  publish-feed = self.callPackage ./publish-feed.nix { inherit (packages) crychic-unwrapped; };
  sign-updates = self.callPackage ./sign-updates.nix {
    inherit distribution;
    inherit (packages) crychic-unwrapped;
  };
})
