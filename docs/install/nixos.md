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

## Without flakes

`default.nix` builds the package, so it works in channel-based configurations and with `nix-build`. It fetches the repository from Git with `builtins.fetchGit`, which needs a flake-enabled Nix.

In your configuration, pass the fetched source as `src` so the build knows its commit and version:

```nix
crychic =
  let
    src = builtins.fetchGit {
      url = "https://github.com/crychic-dev/crychic";
      ref = "stable";
    };
  in
  import src { inherit src; };
```

Then use `crychic.packages.${system}.crychic` or `crychic.overlays.default`. Replace `stable` with `beta` or `main` for other channels.

The flake's `nixConfig` does not apply outside flakes, so add the cache yourself. In a NixOS configuration:

```nix
nix.settings.extra-substituters = [ "https://crychic.cachix.org" ];
nix.settings.extra-trusted-public-keys = [
  "crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI="
];
```

Or pass `--option extra-substituters https://crychic.cachix.org --option extra-trusted-public-keys crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI=` to `nix-build`. These options are ignored unless Nix trusts the user.


## Updates

Update the flake input:

```sh
nix flake update crychic
```

Rebuild your configuration to use the new revision in `flake.lock`.

## Uninstall

Remove the input and package from your configuration, then rebuild.
