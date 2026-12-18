# NixOS / Nix

[English](nixos.md) · [繁體中文](nixos.zh-Hant.md)

无需安装即可运行：

```sh
nix run github:crychic-dev/crychic
```

安装时添加 flake input 并使用 `inputs.crychic.packages.${system}.crychic`，或启用 overlay `inputs.crychic.overlays.default`。预编译的二进制文件位于 `crychic.cachix.org`，首次使用该 flake 时 Nix 会提示是否启用。

## 更新

更新 flake input：

```sh
nix flake update crychic
```

版本取决于锁定的提交，`main` 上可能是 Canary 版。

## 卸载

从配置中删除 input 和软件包，然后重新构建。
