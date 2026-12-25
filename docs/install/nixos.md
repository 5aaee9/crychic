# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

Run the stable release without installing:

```sh
nix run github:crychic-dev/crychic/stable
```

For Beta or Canary, replace `stable` with `beta` or `canary` respectively in either example.

## With flakes

Add the flake input:

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

Then use `inputs.crychic.packages.${system}.crychic`, or apply `inputs.crychic.overlays.default`. Prebuilt binaries are on `crychic.cachix.org`; Nix asks whether to use this cache the first time the flake is used.

## Without flakes

`default.nix` builds the package, so it works in channel-based configurations and with `nix-build`. It needs a flake-enabled Nix.

Fetch it in one of the ways below, then use `crychic.packages.${system}.crychic` or `crychic.overlays.default`. Replace `stable` with `beta` or `canary` for other channels.

### fetchGit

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

### npins

Add a GitHub pin with [npins](https://github.com/andir/npins):

```sh
npins add github crychic-dev crychic --branch stable
```

GitHub's tarball already carries the commit, so `src` is not needed:

```nix
crychic = import (import ./npins).crychic { };
```

Plain Git pins and pins with submodules have no such tarball. Fetch their `revision` with `builtins.fetchGit` and pass it as `src`, as above; otherwise the build is an unversioned development build.

### Binary cache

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

Or the npins pin:

```sh
npins update crychic
```

Then rebuild your configuration to use the new revision.

## Uninstall

Remove the input and package from your configuration, then rebuild.
