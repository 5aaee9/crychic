# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

僅支援 Apple 晶片。從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 為版本號。

開啟 dmg，將 Crychic 拖入「應用程式」。此應用程式未經公證；若 macOS 阻止開啟，請執行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

使用最新版本的 Homebrew，執行以下指令安裝最新[穩定版](https://github.com/crychic-dev/crychic/releases/latest)。

```sh
brew tap-new local/crychic &&
curl -fL https://github.com/crychic-dev/crychic/releases/latest/download/crychic.rb \
  -o "$(brew --repository local/crychic)/Casks/crychic.rb" &&
brew install --cask local/crychic/crychic
```

如果本機 Tap `local/crychic` 已存在，請跳過第一行。

解除安裝請執行 `brew uninstall --cask crychic`

## 更新

Crychic 支援自行更新，可在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

將 Crychic 從「應用程式」移到廢紙簍。
