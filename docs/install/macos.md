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

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

Move Crychic from Applications to the Trash.
