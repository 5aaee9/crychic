# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

無需安裝即可執行穩定版：

```sh
nix run github:crychic-dev/crychic/stable
```

兩個範例中的 `stable` 都可換成 `beta`（測試版）或 `main`（Canary）。

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

安裝時新增 flake input 並使用 `inputs.crychic.packages.${system}.crychic`，或啟用 overlay `inputs.crychic.overlays.default`。預編譯的二進位檔位於 `crychic.cachix.org`，首次使用該 flake 時 Nix 會提示是否啟用。

## 不使用 flakes

`default.nix` 可建置套件，適用於 channel 模式和 `nix-build`。它透過 `builtins.fetchGit` 從 Git 取得儲存庫，需要啟用 flake 的 Nix。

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

然後使用 `crychic.packages.${system}.crychic` 或 `crychic.overlays.default`。`stable` 可換成 `beta` 或 `main`。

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

重新建置設定以使用 `flake.lock` 中鎖定的新版本。

## 解除安裝

從設定中刪除 input 和套件，然後重新建置。
