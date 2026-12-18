# Arch Linux

![Arch Linux](https://img.shields.io/badge/Arch_Linux-555?logo=archlinux)

## 软件源

信任签名密钥，添加软件源，然后安装：

```sh
curl -fsSLO https://updates.crychic.moe/arch/stable/crychic.asc
sudo pacman-key --add crychic.asc
sudo pacman-key --lsign-key "$(gpg --with-colons --show-keys crychic.asc | awk -F: '$1 == "fpr" {print $10; exit}')"
curl -fsSL https://updates.crychic.moe/arch/stable/crychic.conf | sudo tee -a /etc/pacman.conf
sudo pacman -Syu crychic
```

如需测试版或 Canary，将网址中的 `stable` 替换为 `beta` 或 `canary`。

## Releases 中的软件包

从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载 `crychic-<ver>-linux-<arch>.pkg.tar.gz`，（`<arch>` 为 `x86_64` 或 `aarch64`），然后运行：

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

## AUR

```sh
paru -S crychic-git
```

## 更新

运行 `sudo pacman -Syu`；`crychic-git` 通过 AUR 助手更新。软件源和 Releases 中的软件包也支持自行更新，可在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

## 卸载

```sh
sudo pacman -R crychic
```

并从 `/etc/pacman.conf` 中删除 `[crychic]` 段。
