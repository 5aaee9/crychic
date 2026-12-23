# Arch Linux

![Arch Linux](https://img.shields.io/badge/Arch_Linux-555?logo=archlinux)

## リポジトリー

署名鍵を信頼し、リポジトリーを追加してインストールしてください。

```sh
curl -fsSLO https://updates.crychic.moe/arch/stable/crychic.asc
sudo pacman-key --add crychic.asc
sudo pacman-key --lsign-key "$(gpg --with-colons --show-keys crychic.asc | awk -F: '$1 == "fpr" {print $10; exit}')"
curl -fsSL https://updates.crychic.moe/arch/stable/crychic.conf | sudo tee -a /etc/pacman.conf
sudo pacman -Syu crychic
```

ベータ版またはカナリア版を使う場合は、各 URL の `stable` を `beta` または `canary` に置き換えてください。

## Releases のパッケージ

[Releases](https://github.com/crychic-dev/crychic/releases) から `crychic-<ver>-linux-<arch>.pkg.tar.gz`（`<arch>` は `x86_64` または `aarch64`）をダウンロードし、次のコマンドを実行してください。

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

## AUR

```sh
paru -S crychic-git
```

## アップデート

`sudo pacman -Syu` を実行するか、`crychic-git` の場合はお使いの AUR ヘルパーでアップデートしてください。リポジトリーおよび Releases のパッケージは、Crychic アプリ内からもアップデートできます。「アカウントと設定 → このアプリについて → アップデートチャンネル」で、安定版、ベータ版、カナリア版を選択してください。

## アンインストール

```sh
sudo pacman -R crychic
```

続いて、`/etc/pacman.conf` から `[crychic]` セクションを削除してください。
