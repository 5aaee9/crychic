{
  tools,
  packages,
  distribution,
}:

rec {
  native-release = tools.callPackage ./native {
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
  publish-flatpak = tools.callPackage ./flatpak/publish.nix { };
  flatpak-release = tools.callPackage ./flatpak {
    inherit publish-flatpak;
    inherit (packages)
      crychic-unwrapped
      crychic-flatpak-x86_64-linux
      crychic-flatpak-aarch64-linux
      ;
  };
  publish-feed = tools.callPackage ./publish-feed.nix {
    inherit (packages) crychic-unwrapped;
  };
  sign-updates = tools.callPackage ./sign-updates.nix {
    inherit distribution;
    inherit (packages) crychic-unwrapped;
  };
}
