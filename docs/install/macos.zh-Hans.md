# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

仅支持 Apple 芯片。从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 为版本号。

打开 dmg，将 Crychic 拖入“应用程序”。应用未经公证；若 macOS 阻止打开，请运行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

使用最新版本的 Homebrew，运行以下命令安装最新[稳定版](https://github.com/crychic-dev/crychic/releases/latest)。

```sh
brew tap-new local/crychic &&
curl -fL https://github.com/crychic-dev/crychic/releases/latest/download/crychic.rb \
  -o "$(brew --repository local/crychic)/Casks/crychic.rb" &&
brew install --cask local/crychic/crychic
```

如果本地 Tap `local/crychic` 已存在，请跳过第一行。

卸载请运行 `brew uninstall --cask crychic`

## 更新

Crychic 支持自行更新，可在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

## 卸载

将 Crychic 从“应用程序”移到废纸篓。
