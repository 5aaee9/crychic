{
  fetchGoModules,
  go_latest,
  src,
}:

((fetchGoModules.override { go = go_latest; }) {
  # Named after go.sum, not the version, which changes every commit: a changed
  # go.sum refetches and fails on a stale hash instead of reusing old modules.
  name = "crychic-go-modules-${builtins.substring 0 12 (builtins.hashFile "sha256" ../../../go.sum)}";
  inherit src;
  hash = "sha256-CO+ex09rxVEhy6DF01bWhnfXiO7qYk3T3iVhT4gQLME=";
}).overrideAttrs
  {
    # `go mod vendor` omits non-Go directories, including nsgo's Android Java sources.
    postBuild = ''
      nsgoDir=$(go list -mod=readonly -m -f '{{.Dir}}' github.com/nsgo-dev/nsgo)
      cp -r "$nsgoDir/internal/platform/android/java" vendor/github.com/nsgo-dev/nsgo/internal/platform/android/java
      chmod -R u+w vendor/github.com/nsgo-dev/nsgo/internal/platform/android/java
    '';
  }
