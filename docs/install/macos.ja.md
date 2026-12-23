# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

Apple シリコンが必要です。[Releases](https://github.com/crychic-dev/crychic/releases) から `crychic-<ver>-darwin-aarch64.dmg` をダウンロードしてください。`<ver>` はバージョン番号です。

dmg を開き、Crychic を「アプリケーション」にドラッグしてください。このアプリは公証されていないため、macOS にブロックされた場合は次のコマンドを実行してください。

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

```sh
brew install --cask crychic-dev/tap/crychic
```

ほかのチャンネルを使う場合は、`crychic-dev/tap/crychic@beta` または `crychic-dev/tap/crychic@canary` をインストールしてください。同時にインストールできるのは 1 つのチャンネルだけです。

アンインストールするには、`brew uninstall --cask crychic` を実行してください。

## nix-darwin

[NixOS / Nix](nixos.ja.md#flake-を使う) の手順に従って flake input を追加し、nix-darwin の設定にパッケージを記述してください。

```nix
environment.systemPackages = [ inputs.crychic.packages.aarch64-darwin.crychic ];
```

再ビルドすると、アプリは `/Applications/Nix Apps/Crychic.app` に配置されます。バイナリーキャッシュには Linux ビルドしか含まれないため、パッケージは Mac 上で直接ビルドされます。

アップデートするには、`nix flake update crychic` を実行して再ビルドしてください。アンインストールするには、パッケージを削除して再ビルドしてください。

Homebrew がすでにインストールされている場合は、代わりに nix-darwin で cask を管理できます。

```nix
homebrew = {
  enable = true;
  casks = [ "crychic-dev/tap/crychic" ];
};
```

## アップデート

Crychic は自動でアップデートされます。「アカウントと設定 → このアプリについて → アップデートチャンネル」で安定版、ベータ版、またはカナリア版を選択してください。

Nix でインストールしたアプリは Nix 設定と一緒にアップデートされます。詳しくは [nix-darwin](#nix-darwin) を参照してください。

## アンインストール

Crychic を「アプリケーション」から「ゴミ箱」に移動してください。
