# Debian / Ubuntu

![Debian](https://img.shields.io/badge/Debian-555?logo=debian) ![Ubuntu](https://img.shields.io/badge/Ubuntu-555?logo=ubuntu)

## 软件源

```sh
sudo install -d /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/crychic.gpg https://updates.crychic.moe/apt/stable/crychic.gpg
sudo curl -fsSLo /etc/apt/sources.list.d/crychic.sources https://updates.crychic.moe/apt/stable/crychic.sources
sudo apt update
sudo apt install crychic
```

如需测试版或 Canary，将两个网址中的 `stable` 替换为 `beta` 或 `canary`。

## Releases 中的软件包

从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载 `crychic-<ver>-linux-<arch>.deb`，（`<arch>` 为 `x86_64` 或 `aarch64`），然后运行：

```sh
sudo apt install ./crychic-<ver>-linux-<arch>.deb
```

## 更新

运行 `sudo apt upgrade`。Crychic 也支持自行更新，可在“账号与设置 → 关于 → 更新渠道”中选择稳定版、测试版或 Canary。

## 卸载

```sh
sudo apt remove crychic
sudo rm /etc/apt/sources.list.d/crychic.sources /etc/apt/keyrings/crychic.gpg
```
