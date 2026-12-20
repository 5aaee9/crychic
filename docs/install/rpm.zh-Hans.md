# Fedora / RHEL / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![RHEL](https://img.shields.io/badge/Red_Hat-555?logo=redhat) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora / RHEL 10（含 CentOS Stream 10、AlmaLinux 10、Rocky Linux 10）：

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

> RHEL 9 自带 GTK 4.12，不满足 `gtk4 >= 4.14` 要求；请改用 [Flatpak](flatpak.zh-Hans.md) 或 [AppImage](linux.zh-Hans.md)。

openSUSE：

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

如需测试版或 Canary，将网址中的 `stable` 替换为 `beta` 或 `canary`。

## 可选编解码器

RPM 已声明 GStreamer 插件、`xdg-desktop-portal` 和 `libva`（openSUSE 为 `libva2`）的弱依赖。

- Fedora / RHEL：如需 H.264/AAC 解码，可从 RPM Fusion 安装 `gstreamer1-plugin-libav`。
- openSUSE Tumbleweed：可从官方源安装 `gstreamer-plugins-libav`。

## 更新

运行 `sudo dnf upgrade` 或 `sudo zypper update`。

## 卸载

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
