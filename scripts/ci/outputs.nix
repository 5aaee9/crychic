# The output paths flake consumers and publishers get from the tree at $GATE_SRC.
# A path: flake and an explicit src carry no commit, so two trees compare by content.
let
  src = /. + builtins.getEnv "GATE_SRC";
  flake = builtins.getFlake "path:${toString src}";
  inherit (flake.inputs.nixpkgs) lib;
  legacy = import src { inherit src; };
  # CI builds every package and runs every app on this system.
  ciSystem = "x86_64-linux";
  # Outputs that cannot build on a system fail to evaluate there; they have no path to compare.
  tryPath =
    value:
    let
      result = builtins.tryEval (builtins.seq value value);
    in
    if result.success then result.value else null;
  packages =
    system: names:
    lib.mapAttrs (_: package: tryPath package.outPath) (
      if names == null then flake.packages.${system} else lib.getAttrs names flake.packages.${system}
    );
in
lib.genAttrs (builtins.attrNames flake.packages) (
  system:
  {
    # default.nix wraps the same flake, so its package alone covers default.nix.
    legacy = tryPath legacy.packages.${system}.crychic.outPath;
    overlay =
      tryPath
        (import flake.inputs.nixpkgs {
          localSystem = system;
          overlays = [ flake.overlays.default ];
        }).crychic.outPath;
  }
  // (
    if system == ciSystem then
      {
        packages = packages system null;
        apps = lib.mapAttrs (_: app: tryPath app.program) flake.apps.${system};
      }
    else
      # Elsewhere users install the native package.
      {
        packages = packages system [
          "crychic"
          "crychic-unwrapped"
        ];
      }
  )
)
