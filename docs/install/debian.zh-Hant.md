# Debian / Ubuntu

![Debian](https://img.shields.io/badge/Debian-555?logo=debian) ![Ubuntu](https://img.shields.io/badge/Ubuntu-555?logo=ubuntu)

## 軟體庫

```sh
sudo install -d /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/crychic.gpg https://updates.crychic.moe/apt/stable/crychic.gpg
sudo curl -fsSLo /etc/apt/sources.list.d/crychic.sources https://updates.crychic.moe/apt/stable/crychic.sources
sudo apt update
sudo apt install crychic
```

如需測試版或 Canary，將兩個網址中的 `stable` 替換為 `beta` 或 `canary`。

## Releases 中的套件

從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-linux-<arch>.deb`，（`<arch>` 為 `x86_64` 或 `aarch64`），然後執行：

```sh
sudo apt install ./crychic-<ver>-linux-<arch>.deb
```

## 更新

執行 `sudo apt upgrade`。Crychic 也支援自行更新，可在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

## 解除安裝

```sh
sudo apt remove crychic
sudo rm /etc/apt/sources.list.d/crychic.sources /etc/apt/keyrings/crychic.gpg
```
