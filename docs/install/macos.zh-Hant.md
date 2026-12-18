# macOS

[English](macos.md) · [简体中文](macos.zh-Hans.md)

需要 Apple 晶片。從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 是版本號。

開啟 dmg，將 Crychic 拖入「應用程式」。此應用程式未經公證，若 macOS 阻止開啟，執行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## 更新

Crychic 會自行更新。在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

將 Crychic 從「應用程式」移到廢紙簍。
