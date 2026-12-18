# NixOS / Nix

[English](nixos.md) · [简体中文](nixos.zh-Hans.md)

不安裝直接試用：

```sh
nix run github:crychic-dev/crychic
```

安裝時新增 flake input 並使用 `inputs.crychic.packages.${system}.crychic`，或套用 `inputs.crychic.overlays.default`。預編譯的二進位檔在 `crychic.cachix.org`，首次使用 flake 時會詢問是否啟用。

## 更新

更新 flake input：

```sh
nix flake update crychic
```

版本取決於鎖定的提交，`main` 上可能是 Canary 版。

## 解除安裝

從配置中刪除 input 和軟體包，然後重新建置。
