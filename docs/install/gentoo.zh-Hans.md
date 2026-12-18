# Gentoo

![Gentoo](https://img.shields.io/badge/Gentoo-555?logo=gentoo)

需要本地 Overlay，路径为 `/var/db/repos/local` (glibc, amd64 / arm64).

从 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下载最新稳定版的 `crychic-bin-<ver>.ebuild`。 请按下载的文件名替换命令中的占位符。

```sh
pkg=/var/db/repos/local/net-im/crychic-bin
sudo install -Dm644 -t "$pkg" crychic-bin-1.2.3.ebuild
sudo ebuild "$pkg/crychic-bin-1.2.3.ebuild" manifest
echo "net-im/crychic-bin ~$(portageq envvar ARCH)" | sudo tee /etc/portage/package.accept_keywords/crychic-bin
sudo emerge net-im/crychic-bin
```

更新时重复以上步骤。卸载：

```sh
sudo emerge --deselect net-im/crychic-bin && sudo emerge --depclean net-im/crychic-bin
```
