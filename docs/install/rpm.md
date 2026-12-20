# Fedora / RHEL / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![RHEL](https://img.shields.io/badge/Red_Hat-555?logo=redhat) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora / RHEL 10 (including CentOS Stream 10, AlmaLinux 10, and Rocky Linux 10):

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

> RHEL 9 ships GTK 4.12 and does not meet the `gtk4 >= 4.14` requirement; use [Flatpak](flatpak.md) or [AppImage](linux.md) instead.

openSUSE:

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

For Beta or Canary, replace `stable` with `beta` or `canary` in the URL.

## Optional Codecs

The RPM declares weak dependencies for GStreamer plugins, `xdg-desktop-portal`, and `libva` (`libva2` on openSUSE).

- Fedora / RHEL: install `gstreamer1-plugin-libav` from RPM Fusion if H.264/AAC decoding is needed.
- openSUSE Tumbleweed: `gstreamer-plugins-libav` is available from the official repository.

## Updates

Run `sudo dnf upgrade` or `sudo zypper update`.

## Uninstall

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
