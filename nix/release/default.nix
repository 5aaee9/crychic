{
  pkgs,
  distribution,
  releaseFiles,
  dist,
}:

rec {
  expired-builds = pkgs.callPackage ./expired-builds.nix { };
  native-release = pkgs.callPackage ./native {
    inherit distribution expired-builds;
    inherit (releaseFiles) repositories;
  };
  publish-flatpak = pkgs.callPackage ./flatpak/publish.nix { };
  flatpak-release = pkgs.callPackage ./flatpak { inherit distribution publish-flatpak; };
  homebrew-release = pkgs.callPackage ./homebrew.nix { inherit (releaseFiles) cask; };
  fdroid-release = pkgs.callPackage ./fdroid.nix {
    inherit expired-builds;
    inherit (distribution.aarch64-android) apk;
  };
  publish-feed = pkgs.callPackage ./publish-feed.nix { };
  sign-updates = pkgs.callPackage ./sign-updates.nix { inherit releaseFiles; };
  sign-android = pkgs.callPackage ./sign-android.nix { inherit (distribution.aarch64-android) apk; };
  publish-release = pkgs.callPackage ./publish.nix {
    inherit
      sign-android
      sign-updates
      publish-feed
      expired-builds
      dist
      ;
  };
}
