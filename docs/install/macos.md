# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

Requires Apple Silicon. Download `crychic-<ver>-darwin-aarch64.dmg` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<ver>` is the version.

Open the dmg and drag Crychic into Applications. The app is not notarized; if macOS blocks it, run:

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

Download `crychic.rb` from the latest stable [Releases](https://github.com/crychic-dev/crychic/releases/latest) page.

```sh
brew tap-new local/crychic
mkdir -p "$(brew --repository local/crychic)/Casks"
cp crychic.rb "$(brew --repository local/crychic)/Casks/crychic.rb"
brew install --cask local/crychic/crychic
```

Uninstall with `brew uninstall --cask crychic`

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

Move Crychic from Applications to the Trash.
