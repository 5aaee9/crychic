# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

Run the stable release without installing:

```sh
nix run github:crychic-dev/crychic/stable
```

For Beta or Canary, replace `stable` with `beta` or `main` respectively in either example.

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

To install it, add the flake input and use `inputs.crychic.packages.${system}.crychic`, or apply `inputs.crychic.overlays.default`. Prebuilt binaries are on `crychic.cachix.org`; Nix asks whether to use this cache the first time the flake is used.

## Updates

Update the flake input:

```sh
nix flake update crychic
```

Rebuild your configuration to use the new revision in `flake.lock`.

## Uninstall

Remove the input and package from your configuration, then rebuild.
