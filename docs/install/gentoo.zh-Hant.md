# Gentoo

![Gentoo](https://img.shields.io/badge/Gentoo-555?logo=gentoo)

需要本機 Overlay，路徑為 `/var/db/repos/local` (glibc, amd64 / arm64).

從 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下載最新穩定版的 `crychic-bin-<ver>.ebuild`。 請依下載的檔名替換指令中的預留位置。

```sh
pkg=/var/db/repos/local/net-im/crychic-bin
sudo install -Dm644 -t "$pkg" crychic-bin-1.2.3.ebuild
sudo ebuild "$pkg/crychic-bin-1.2.3.ebuild" manifest
echo "net-im/crychic-bin ~$(portageq envvar ARCH)" | sudo tee /etc/portage/package.accept_keywords/crychic-bin
sudo emerge net-im/crychic-bin
```

更新時重複以上步驟。解除安裝：

```sh
sudo emerge --deselect net-im/crychic-bin && sudo emerge --depclean net-im/crychic-bin
```
