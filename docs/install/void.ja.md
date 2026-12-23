# Void Linux

![Void Linux](https://img.shields.io/badge/Void_Linux-555?logo=voidlinux)

glibc: `x86_64` / `aarch64`

## リポジトリーー

```sh
sudo mkdir -p /etc/xbps.d
echo 'repository=https://updates.crychic.moe/xbps/stable' | sudo tee /etc/xbps.d/crychic.conf
sudo xbps-install -S crychic
```

ほかのチャンネルを使う場合は、`stable` を `beta` または `canary` に置き換えてください。

## Releases からインストール

[Releases](https://github.com/crychic-dev/crychic/releases/latest) ページから最新安定版の `crychic-<ver>_1.<arch>.xbps` をダウンロードし、プレースホルダーをファイル名に含まれるバージョンとアーキテクチャに置き換えてください。

```sh
xbps-rindex -a crychic-1.2.3_1.x86_64.xbps
sudo xbps-install -R "$PWD" crychic
```

アップデート時は同じ手順を繰り返してください。

アンインストールするには、次のコマンドを実行してください。

```sh
sudo xbps-remove crychic
```
