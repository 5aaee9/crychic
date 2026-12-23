# Debian / Ubuntu

![Debian](https://img.shields.io/badge/Debian-555?logo=debian) ![Ubuntu](https://img.shields.io/badge/Ubuntu-555?logo=ubuntu)

## リポジトリー

```sh
sudo install -d /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/crychic.gpg https://updates.crychic.moe/apt/stable/crychic.gpg
sudo curl -fsSLo /etc/apt/sources.list.d/crychic.sources https://updates.crychic.moe/apt/stable/crychic.sources
sudo apt update
sudo apt install crychic
```

ベータ版またはカナリア版を使う場合は、両方の URL の `stable` を `beta` または `canary` に置き換えてください。

## Releases のパッケージ

[Releases](https://github.com/crychic-dev/crychic/releases) から `crychic-<ver>-linux-<arch>.deb`（`<arch>` は `x86_64` または `aarch64`）をダウンロードし、次のコマンドを実行してください。

```sh
sudo apt install ./crychic-<ver>-linux-<arch>.deb
```

## アップデート

`sudo apt upgrade` を実行してください。Crychic アプリ内からもアップデートできます。「アカウントと設定 → このアプリについて → アップデートチャンネル」で、安定版、ベータ版、カナリア版を選択してください。

## アンインストール

```sh
sudo apt remove crychic
sudo rm /etc/apt/sources.list.d/crychic.sources /etc/apt/keyrings/crychic.gpg
```
