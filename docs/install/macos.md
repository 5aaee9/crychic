# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

Requires Apple Silicon. Download `crychic-<ver>-darwin-aarch64.dmg` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<ver>` is the version.

Open the dmg and drag Crychic into Applications. The app is not notarized; if macOS blocks it, run:

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

```sh
brew install --cask crychic-dev/tap/crychic
```

For other channels, install `crychic-dev/tap/crychic@beta` or `crychic-dev/tap/crychic@canary`. Only one channel can be installed at a time.

Uninstall with `brew uninstall --cask crychic`

## nix-darwin

Add the flake input as described in [NixOS / Nix](nixos.md#with-flakes), then add the package to your nix-darwin configuration:

```nix
environment.systemPackages = [ inputs.crychic.packages.aarch64-darwin.crychic ];
```

After a rebuild, the app is at `/Applications/Nix Apps/Crychic.app`. The binary cache only has Linux builds, so your Mac builds the package itself.

To update, run `nix flake update crychic` and rebuild. To uninstall, remove the package and rebuild.

If you already have Homebrew installed, nix-darwin can manage the cask instead:

```nix
homebrew = {
  enable = true;
  casks = [ "crychic-dev/tap/crychic" ];
};
```

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

Copies installed through Nix update with your Nix configuration, as described in [nix-darwin](#nix-darwin).

## Uninstall

Move Crychic from Applications to the Trash.
