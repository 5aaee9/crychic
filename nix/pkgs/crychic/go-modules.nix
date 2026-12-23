{
  fetchGoModules,
  go_latest,
  src,
}:

(fetchGoModules.override { go = go_latest; }) {
  # Named after go.sum, not the version, which changes every commit: a changed
  # go.sum refetches and fails on a stale hash instead of reusing old modules.
  name = "crychic-go-modules-${builtins.substring 0 12 (builtins.hashFile "sha256" ../../../go.sum)}";
  inherit src;
  hash = "sha256-PgtJHrmqFi+KHerQagMiLxwgFmU6+iRYmRHx6tMOirA=";
}
