# Flatpak

![Flatpak](https://img.shields.io/badge/Flatpak-555?logo=flatpak)

```sh
flatpak install --user https://updates.crychic.moe/flatpak/stable.flatpakref
```

Flathub ランタイムは自動的に追加されます。

## アップデート

ソフトウェアセンターから更新するか、`flatpak update` を実行してください。

ベータ版またはカナリア版を使う場合は、対応するブランチをインストールしてください。

```sh
flatpak install --user https://updates.crychic.moe/flatpak/beta.flatpakref
flatpak install --user https://updates.crychic.moe/flatpak/canary.flatpakref
```

## アンインストール

```sh
flatpak uninstall --user moe.crychic.crychic
```
