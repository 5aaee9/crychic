# macOS

[简体中文](macos.zh-Hans.md) · [繁體中文](macos.zh-Hant.md)

Requires Apple Silicon. Download `crychic-<ver>-darwin-aarch64.dmg` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<ver>` is the version.

Open the dmg and drag Crychic into Applications. The app is not notarized; if macOS blocks it, run:

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

Move Crychic from Applications to the Trash.
