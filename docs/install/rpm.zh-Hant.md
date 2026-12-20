# Fedora / RHEL / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![RHEL](https://img.shields.io/badge/Red_Hat-555?logo=redhat) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora / RHEL 10（含 CentOS Stream 10、AlmaLinux 10、Rocky Linux 10）：

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

> RHEL 9 內建 GTK 4.12，不滿足 `gtk4 >= 4.14` 要求；請改用 [Flatpak](flatpak.zh-Hant.md) 或 [AppImage](linux.zh-Hant.md)。

openSUSE：

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

如需測試版或 Canary，將網址中的 `stable` 替換為 `beta` 或 `canary`。

## 可選編解碼器

RPM 已宣告 GStreamer 外掛、`xdg-desktop-portal` 和 `libva`（openSUSE 為 `libva2`）的弱依賴。

- Fedora / RHEL：如需 H.264/AAC 解碼，可從 RPM Fusion 安裝 `gstreamer1-plugin-libav`。
- openSUSE Tumbleweed：可從官方套件庫安裝 `gstreamer-plugins-libav`。

## 更新

執行 `sudo dnf upgrade` 或 `sudo zypper update`。

## 解除安裝

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
