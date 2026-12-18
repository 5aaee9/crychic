# Gentoo

![Gentoo](https://img.shields.io/badge/Gentoo-555?logo=gentoo)

Requires a local overlay at `/var/db/repos/local` (glibc, amd64 / arm64).

Download `crychic-bin-<ver>.ebuild` from the latest stable [Releases](https://github.com/crychic-dev/crychic/releases/latest) page. Replace the placeholders with the downloaded filename’s version and architecture.

```sh
pkg=/var/db/repos/local/net-im/crychic-bin
sudo install -Dm644 -t "$pkg" crychic-bin-1.2.3.ebuild
sudo ebuild "$pkg/crychic-bin-1.2.3.ebuild" manifest
echo "net-im/crychic-bin ~$(portageq envvar ARCH)" | sudo tee /etc/portage/package.accept_keywords/crychic-bin
sudo emerge net-im/crychic-bin
```

Repeat for updates. To uninstall:

```sh
sudo emerge --deselect net-im/crychic-bin && sudo emerge --depclean net-im/crychic-bin
```
