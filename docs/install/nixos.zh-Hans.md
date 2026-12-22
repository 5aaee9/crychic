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

## 不使用 flakes

`default.nix` 可构建软件包，适用于 channel 模式和 `nix-build`。它通过 `builtins.fetchGit` 从 Git 获取仓库，需要启用 flake 的 Nix。

在配置中，把获取到的源码作为 `src` 传入，构建才能得知 commit 和版本：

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

然后使用 `crychic.packages.${system}.crychic` 或 `crychic.overlays.default`。`stable` 可换成 `beta` 或 `main`。

flake 的 `nixConfig` 在 flake 之外不生效，需要自行添加缓存。在 NixOS 配置中：

```nix
nix.settings.extra-substituters = [ "https://crychic.cachix.org" ];
nix.settings.extra-trusted-public-keys = [
  "crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI="
];
```

或给 `nix-build` 传 `--option extra-substituters https://crychic.cachix.org --option extra-trusted-public-keys crychic.cachix.org-1:4m+TnbPI+CZ0NxH4elwl8YWX/9HdtwnvxgDVUdrw0cI=`。这些选项仅在 Nix 信任该用户时生效。


## 更新

更新 flake input：

```sh
nix flake update crychic
```

重新构建配置以使用 `flake.lock` 中锁定的新版本。

## 卸载

从配置中删除 input 和软件包，然后重新构建。
