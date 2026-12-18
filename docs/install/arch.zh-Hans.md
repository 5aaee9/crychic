# Arch Linux

[English](arch.md) · [繁體中文](arch.zh-Hant.md)

从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载。`<ver>` 是版本号，`<arch>` 是 `x86_64` 或 `aarch64`。

安装预编译包：

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

或用 Release 附带的 `PKGBUILD` 执行 `makepkg -si` 构建。

## 更新

Crychic 会自行更新。在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

## 卸载

```sh
sudo pacman -R crychic
```
