{
  pkgs,
  distribution,
  releaseFiles,
  dist,
}:

rec {
  native-release = pkgs.callPackage ./native {
    inherit distribution;
    inherit (releaseFiles) repositories;
  };
  publish-flatpak = pkgs.callPackage ./flatpak/publish.nix { };
  flatpak-release = pkgs.callPackage ./flatpak { inherit distribution publish-flatpak; };
  homebrew-release = pkgs.callPackage ./homebrew.nix { inherit (releaseFiles) cask; };
  publish-feed = pkgs.callPackage ./publish-feed.nix { };
  sign-updates = pkgs.callPackage ./sign-updates.nix { inherit releaseFiles; };
  canary-release = pkgs.callPackage ./canary.nix { inherit sign-updates publish-feed dist; };
}
