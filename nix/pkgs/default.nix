{
  pkgs,
  packages,
  distribution,
}:

pkgs.lib.makeScope pkgs.newScope (self: {
  inherit (packages.crychic-unwrapped) nsgo;

  libdmg-hfsplus = self.callPackage ./libdmg-hfsplus/package.nix { };
  appimage-type2-runtime = self.callPackage ./appimage-type2-runtime/package.nix { };

  native-release = self.callPackage ../release/native/default.nix {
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
  publish-flatpak = self.callPackage ../release/flatpak/publish.nix { };
  flatpak-release = self.callPackage ../release/flatpak/default.nix {
    inherit (packages)
      crychic-unwrapped
      crychic-flatpak-x86_64-linux
      crychic-flatpak-aarch64-linux
      ;
  };
  publish-feed = self.callPackage ../release/publish-feed.nix {
    inherit (packages) crychic-unwrapped;
  };
  sign-updates = self.callPackage ../release/sign-updates.nix {
    inherit distribution;
    inherit (packages) crychic-unwrapped;
  };
})
