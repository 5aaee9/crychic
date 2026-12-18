# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

無需安裝即可執行：

```sh
nix run github:crychic-dev/crychic
```

安裝時新增 flake input 並使用 `inputs.crychic.packages.${system}.crychic`，或啟用 overlay `inputs.crychic.overlays.default`。預編譯的二進位檔位於 `crychic.cachix.org`，首次使用該 flake 時 Nix 會提示是否啟用。

## 更新

更新 flake input：

```sh
nix flake update crychic
```

版本取決於鎖定的提交，`main` 上可能是 Canary 版。

## 解除安裝

從設定中刪除 input 和套件，然後重新建置。
