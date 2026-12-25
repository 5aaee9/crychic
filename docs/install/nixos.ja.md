# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

インストールせずに安定版を実行できます。

```sh
nix run github:crychic-dev/crychic/stable
```

ベータ版またはカナリア版を使う場合は、どちらの例でも `stable` をそれぞれ `beta` または `canary` に置き換えてください。

## Flake を使う

flake の input を追加します。

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

その後、`inputs.crychic.packages.${system}.crychic` を使用するか、`inputs.crychic.overlays.default` を適用してください。事前ビルド済みのバイナリーは `crychic.cachix.org` に用意されており、flake の初回利用時にこのキャッシュを使うかどうか Nix が確認します。

## Flake を使わない

`default.nix` でパッケージをビルドするため、チャンネルベースの設定や `nix-build` でも利用できます。flake を有効にした Nix が必要です。

次のいずれかの方法でソースを取得し、`crychic.packages.${system}.crychic` または `crychic.overlays.default` を使用してください。ほかのチャンネルを使う場合は、`stable` を `beta` または `canary` に置き換えてください。

### fetchGit

ビルド時にコミットとバージョンを認識できるよう、設定内で取得したソースを `src` として渡してください。

```nix
crychic =
  let
    src = builtins.fetchGit {
      url = "https://github.com/crychic-dev/crychic";
      ref = "stable";
    };
  in
  import src { inherit src; };
```

### npins

[npins](https://github.com/andir/npins) で GitHub ピンを追加します。

```sh
npins add github crychic-dev crychic --branch stable
```

GitHub の tarball にはすでにコミット情報が含まれているため、`src` を渡す必要はありません。

```nix
crychic = import (import ./npins).crychic { };
```

通常の Git ピンやサブモジュールを含むピンにはこのような tarball がありません。上記の例と同様に `builtins.fetchGit` で `revision` を取得して `src` として渡してください。渡さない場合、バージョン情報のない開発ビルドになります。

### バイナリーキャッシュ

flake の `nixConfig` は flake の外では適用されないため、キャッシュを手動で追加する必要があります。NixOS の設定には次のように記述します。

```nix
nix.settings.extra-substituters = [ "https://crychic.cachix.org" ];
nix.settings.extra-trusted-public-keys = [
  "crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI="
];
```

または、`nix-build` に `--option extra-substituters https://crychic.cachix.org --option extra-trusted-public-keys crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI=` を渡してください。Nix が実行ユーザーを信頼していない場合、これらのオプションは無視されます。

## アップデート

flake の input を更新します。

```sh
nix flake update crychic
```

または、npins のピンを更新します。

```sh
npins update crychic
```

その後、新しいリビジョンを使うために設定を再ビルドしてください。

## アンインストール

設定から input とパッケージを削除し、再ビルドしてください。
