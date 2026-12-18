# Arch Linux

![Arch Linux](https://img.shields.io/badge/Arch_Linux-555?logo=archlinux)

## 軟體庫

信任簽名金鑰，新增軟體庫，然後安裝：

```sh
curl -fsSLO https://updates.crychic.moe/arch/stable/crychic.asc
sudo pacman-key --add crychic.asc
sudo pacman-key --lsign-key "$(gpg --with-colons --show-keys crychic.asc | awk -F: '$1 == "fpr" {print $10; exit}')"
curl -fsSL https://updates.crychic.moe/arch/stable/crychic.conf | sudo tee -a /etc/pacman.conf
sudo pacman -Syu crychic
```

如需測試版或 Canary，將網址中的 `stable` 替換為 `beta` 或 `canary`。

## Releases 中的套件

從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-linux-<arch>.pkg.tar.gz`，（`<arch>` 為 `x86_64` 或 `aarch64`），然後執行：

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

## AUR

```sh
paru -S crychic-git
```

## 更新

執行 `sudo pacman -Syu`；`crychic-git` 通過 AUR 助手更新。軟體庫和 Releases 中的套件也支援自行更新，可在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

```sh
sudo pacman -R crychic
```

並從 `/etc/pacman.conf` 中刪除 `[crychic]` 段。
