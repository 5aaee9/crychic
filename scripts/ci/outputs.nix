# The output paths every flake consumer and publisher gets from the tree at $GATE_SRC.
# A path: flake and an explicit src carry no commit, so two trees compare by content.
let
  src = /. + builtins.getEnv "GATE_SRC";
  flake = builtins.getFlake "path:${toString src}";
  inherit (flake.inputs.nixpkgs) lib;
  legacy = import src { inherit src; };
  # Outputs that cannot build on a system fail to evaluate there; they have no path to compare.
  tryPath =
    value:
    let
      result = builtins.tryEval (builtins.seq value value);
    in
    if result.success then result.value else null;
in
lib.genAttrs (builtins.attrNames flake.packages) (system: {
  packages = lib.mapAttrs (_: package: tryPath package.outPath) flake.packages.${system};
  # default.nix wraps the same flake, so its package alone covers default.nix.
  legacy = tryPath legacy.packages.${system}.crychic.outPath;
  apps = lib.mapAttrs (_: app: tryPath app.program) flake.apps.${system};
  overlay =
    tryPath
      (import flake.inputs.nixpkgs {
        localSystem = system;
        overlays = [ flake.overlays.default ];
      }).crychic.outPath;
})
