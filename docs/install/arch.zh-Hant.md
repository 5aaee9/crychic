# Arch Linux

[English](arch.md) · [简体中文](arch.zh-Hans.md)

從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載。`<ver>` 是版本號，`<arch>` 是 `x86_64` 或 `aarch64`。

安裝預先編譯的套件：

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

或用 Release 附帶的 `PKGBUILD` 執行 `makepkg -si` 建置。

## 更新

Crychic 會自行更新。在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

```sh
sudo pacman -R crychic
```
