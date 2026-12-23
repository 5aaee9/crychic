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

## nix-darwin

按 [NixOS / Nix](nixos.zh-Hans.md#使用-flakes) 添加 flake input，然后在 nix-darwin 配置中加入软件包：

```nix
environment.systemPackages = [ inputs.crychic.packages.aarch64-darwin.crychic ];
```

重新构建后，应用位于 `/Applications/Nix Apps/Crychic.app`。二进制缓存只有 Linux 版本，因此软件包会在本机构建。

更新请运行 `nix flake update crychic` 并重新构建。卸载请删除该软件包并重新构建。

如果已安装 Homebrew，也可以让 nix-darwin 管理 cask：

```nix
homebrew = {
  enable = true;
  casks = [ "crychic-dev/tap/crychic" ];
};
```

## 更新

Crychic 支持自行更新，可在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

通过 Nix 安装的副本随 Nix 配置更新，见 [nix-darwin](#nix-darwin)。

## 卸载

将 Crychic 从“应用程序”移到废纸篓。
