# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

僅支援 Apple 晶片。從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 為版本號。

開啟 dmg，將 Crychic 拖入「應用程式」。此應用程式未經公證；若 macOS 阻止開啟，請執行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

```sh
brew install --cask crychic-dev/tap/crychic
```

其他更新頻道請安裝 `crychic-dev/tap/crychic@beta` 或 `crychic-dev/tap/crychic@canary`。同一時間只能安裝一個頻道的版本。

解除安裝請執行 `brew uninstall --cask crychic`

## 更新

Crychic 支援自行更新，可在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

將 Crychic 從「應用程式」移到廢紙簍。
