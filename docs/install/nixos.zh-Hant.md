# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

無需安裝即可執行穩定版：

```sh
nix run github:crychic-dev/crychic/stable
```

兩個範例中的 `stable` 都可換成 `beta`（測試版）或 `canary`（Canary）。

## 使用 flakes

新增 flake input：

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

然後使用 `inputs.crychic.packages.${system}.crychic`，或啟用 overlay `inputs.crychic.overlays.default`。預編譯的二進位檔位於 `crychic.cachix.org`，首次使用該 flake 時 Nix 會提示是否啟用。

## 不使用 flakes

`default.nix` 可建置套件，適用於 channel 模式和 `nix-build`。它需要啟用 flake 的 Nix。

用下面任一方式取得原始碼，然後使用 `crychic.packages.${system}.crychic` 或 `crychic.overlays.default`。`stable` 可換成 `beta` 或 `canary`。

### fetchGit

在設定中，把取得的原始碼作為 `src` 傳入，建置才能得知 commit 和版本：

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

用 [npins](https://github.com/andir/npins) 新增 GitHub pin：

```sh
npins add github crychic-dev crychic --branch stable
```

GitHub 的 tarball 已包含 commit 資訊，無需傳入 `src`：

```nix
crychic = import (import ./npins).crychic { };
```

一般 Git pin 和啟用 submodules 的 pin 不使用這種 tarball。請用 `builtins.fetchGit` 取得其 `revision`，並按上例作為 `src` 傳入，否則得到的是沒有版本資訊的開發建置。

### 二進位快取

flake 的 `nixConfig` 在 flake 之外不生效，需要自行新增快取。在 NixOS 設定中：

```nix
nix.settings.extra-substituters = [ "https://crychic.cachix.org" ];
nix.settings.extra-trusted-public-keys = [
  "crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI="
];
```

或給 `nix-build` 傳 `--option extra-substituters https://crychic.cachix.org --option extra-trusted-public-keys crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI=`。這些選項僅在 Nix 信任該使用者時生效。


## 更新

更新 flake input：

```sh
nix flake update crychic
```

或更新 npins pin：

```sh
npins update crychic
```

然後重新建置設定以使用新版本。

## 解除安裝

從設定中刪除 input 和套件，然後重新建置。
