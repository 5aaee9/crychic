# Gentoo

![Gentoo](https://img.shields.io/badge/Gentoo-555?logo=gentoo)

`/var/db/repos/local` にローカルオーバーレイが必要です（glibc、amd64 / arm64）。

[Releases](https://github.com/crychic-dev/crychic/releases/latest) ページから最新安定版の `crychic-bin-<ver>.ebuild` をダウンロードし、プレースホルダーをファイル名に含まれるバージョンに置き換えてください。

```sh
pkg=/var/db/repos/local/net-im/crychic-bin
sudo install -Dm644 -t "$pkg" crychic-bin-1.2.3.ebuild
sudo ebuild "$pkg/crychic-bin-1.2.3.ebuild" manifest
echo "net-im/crychic-bin ~$(portageq envvar ARCH)" | sudo tee /etc/portage/package.accept_keywords/crychic-bin
sudo emerge net-im/crychic-bin
```

アップデート時は同じ手順を繰り返してください。

アンインストールするには、次のコマンドを実行してください。

```sh
sudo emerge --deselect net-im/crychic-bin && sudo emerge --depclean net-im/crychic-bin
```
