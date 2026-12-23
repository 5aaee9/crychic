# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

仅支持 Apple 芯片。从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 为版本号。

打开 dmg，将 Crychic 拖入“应用程序”。应用未经公证；若 macOS 阻止打开，请运行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

```sh
brew install --cask crychic-dev/tap/crychic
```

其他更新渠道请安装 `crychic-dev/tap/crychic@beta` 或 `crychic-dev/tap/crychic@canary`。同一时间只能安装一个渠道的版本。

卸载请运行 `brew uninstall --cask crychic`

## 更新

Crychic 支持自行更新，可在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

## 卸载

将 Crychic 从“应用程序”移到废纸篓。
