# Flatpak

![Flatpak](https://img.shields.io/badge/Flatpak-555?logo=flatpak)

[![Crychic をインストール](https://img.shields.io/badge/Install-Stable-454c5a?style=for-the-badge&logo=flatpak&logoColor=white)](https://redirect.crychic.moe/flatpak+https/updates.crychic.moe/flatpak/stable.flatpakref)

ソフトウェアセンターで開くか、次のコマンドを実行してください。

```sh
flatpak install --user https://updates.crychic.moe/flatpak/stable.flatpakref
```

Flathub ランタイムは自動的に追加されます。

## アップデート

ソフトウェアセンターから更新するか、`flatpak update` を実行してください。

ベータ版またはカナリア版を使う場合は、対応するブランチをインストールしてください。

[![Crychic ベータ版をインストール](https://img.shields.io/badge/Install-Beta-454c5a?style=for-the-badge&logo=flatpak&logoColor=white)](https://redirect.crychic.moe/flatpak+https/updates.crychic.moe/flatpak/beta.flatpakref)
[![Crychic カナリア版をインストール](https://img.shields.io/badge/Install-Canary-454c5a?style=for-the-badge&logo=flatpak&logoColor=white)](https://redirect.crychic.moe/flatpak+https/updates.crychic.moe/flatpak/canary.flatpakref)

```sh
flatpak install --user https://updates.crychic.moe/flatpak/beta.flatpakref
flatpak install --user https://updates.crychic.moe/flatpak/canary.flatpakref
```

## アンインストール

```sh
flatpak uninstall --user moe.crychic.crychic
```
