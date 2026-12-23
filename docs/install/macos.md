# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

Requires Apple Silicon. Download `crychic-<ver>-darwin-aarch64.dmg` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<ver>` is the version.

Open the dmg and drag Crychic into Applications. The app is not notarized; if macOS blocks it, run:

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

Run the following commands with an up-to-date Homebrew installation to install the latest stable [release](https://github.com/crychic-dev/crychic/releases/latest).

```sh
brew tap-new local/crychic &&
curl -fL https://github.com/crychic-dev/crychic/releases/latest/download/crychic.rb \
  -o "$(brew --repository local/crychic)/Casks/crychic.rb" &&
brew install --cask local/crychic/crychic
```

If the `local/crychic` tap already exists, skip the first line.

Uninstall with `brew uninstall --cask crychic`

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

Move Crychic from Applications to the Trash.
