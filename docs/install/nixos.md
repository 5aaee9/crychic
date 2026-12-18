# NixOS / Nix

[简体中文](nixos.zh-Hans.md) · [繁體中文](nixos.zh-Hant.md)

Run without installing:

```sh
nix run github:crychic-dev/crychic
```

To install it, add the flake input and use `inputs.crychic.packages.${system}.crychic`, or apply `inputs.crychic.overlays.default`. Prebuilt binaries are on `crychic.cachix.org`; Nix asks whether to use this cache the first time the flake is used.

## Updates

Update the flake input:

```sh
nix flake update crychic
```

The version follows the commit you pin, so `main` may be a Canary build.

## Uninstall

Remove the input and package from your configuration, then rebuild.
