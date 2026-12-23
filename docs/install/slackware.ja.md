# Slackware

![Slackware](https://img.shields.io/badge/Slackware-555?logo=slackware)

x86_64、GTK ≥ 4.14

## リポジトリーー

`/etc/slackpkg/slackpkgplus.conf` に以下を追記してください。

```sh
REPOPLUS+=( crychic )
MIRRORPLUS['crychic']=https://updates.crychic.moe/slackware/stable/
```

```sh
sudo slackpkg update gpg
sudo slackpkg update
sudo slackpkg install crychic
```

ほかのチャンネルを使う場合は、`stable` を `beta` または `canary` に置き換えてください。

## Releases からインストール

[Releases](https://github.com/crychic-dev/crychic/releases/latest) ページから最新安定版の `crychic-<ver>-x86_64-1.txz` をダウンロードし、プレースホルダーをファイル名に含まれるバージョンに置き換えてください。

```sh
sudo upgradepkg --install-new crychic-1.2.3-x86_64-1.txz
```

アップデート時は同じ手順を繰り返してください。

アンインストールするには、次のコマンドを実行してください。

```sh
sudo removepkg crychic
```
