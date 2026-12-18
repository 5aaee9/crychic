{
  tools,
  distribution,
  releaseFiles,
  dist,
}:

rec {
  native-release = tools.callPackage ./native {
    inherit distribution;
    inherit (releaseFiles) repositories;
  };
  publish-flatpak = tools.callPackage ./flatpak/publish.nix { };
  flatpak-release = tools.callPackage ./flatpak { inherit distribution publish-flatpak; };
  publish-feed = tools.callPackage ./publish-feed.nix { };
  sign-updates = tools.callPackage ./sign-updates.nix { inherit releaseFiles; };
  canary-release = tools.callPackage ./canary.nix { inherit sign-updates publish-feed dist; };
}
