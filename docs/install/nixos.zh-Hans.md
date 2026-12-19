# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

无需安装即可运行稳定版：

```sh
nix run github:crychic-dev/crychic/stable
```

两个示例中的 `stable` 可换成 `beta`（测试版）或 `main`（Canary）。

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

安装时添加 flake input 并使用 `inputs.crychic.packages.${system}.crychic`，或启用 overlay `inputs.crychic.overlays.default`。预编译的二进制文件位于 `crychic.cachix.org`，首次使用该 flake 时 Nix 会提示是否启用。

## 更新

更新 flake input：

```sh
nix flake update crychic
```

重新构建配置以使用 `flake.lock` 中锁定的新版本。

## 卸载

从配置中删除 input 和软件包，然后重新构建。
