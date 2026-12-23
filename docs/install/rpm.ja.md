# Fedora / RHEL / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![RHEL](https://img.shields.io/badge/Red_Hat-555?logo=redhat) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora / RHEL 10（CentOS Stream 10、AlmaLinux 10、Rocky Linux 10 を含む）：

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

> RHEL 9 には GTK 4.12 が同梱されており、`gtk4 >= 4.14` の要件を満たしません。代わりに [Flatpak](flatpak.ja.md) または [AppImage](linux.ja.md) を使用してください。

openSUSE：

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

ベータ版またはカナリア版を使う場合は、URL の `stable` を `beta` または `canary` に置き換えてください。

## オプションのコーデック

RPM は GStreamer プラグイン、`xdg-desktop-portal`、`libva`（openSUSE では `libva2`）を弱い依存関係として宣言しています。

- Fedora / RHEL：H.264/AAC のデコードが必要な場合は、RPM Fusion から `gstreamer1-plugin-libav` をインストールしてください。
- openSUSE Tumbleweed：公式リポジトリーから `gstreamer-plugins-libav` をインストールできます。

## アップデート

`sudo dnf upgrade` または `sudo zypper update` を実行してください。

## アンインストール

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
