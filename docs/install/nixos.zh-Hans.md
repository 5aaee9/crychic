# NixOS / Nix

![NixOS](https://img.shields.io/badge/NixOS-555?logo=nixos)

无需安装即可运行稳定版：

```sh
nix run github:crychic-dev/crychic/stable
```

两个示例中的 `stable` 可换成 `beta`（测试版）或 `canary`（Canary）。

## 使用 flakes

添加 flake input：

```nix
inputs.crychic.url = "github:crychic-dev/crychic/stable";
```

然后使用 `inputs.crychic.packages.${system}.crychic`，或启用 overlay `inputs.crychic.overlays.default`。预编译的二进制文件位于 `crychic.cachix.org`，首次使用该 flake 时 Nix 会提示是否启用。

## 不使用 flakes

`default.nix` 可构建软件包，适用于 channel 模式和 `nix-build`。它需要启用 flake 的 Nix。

用下面任一方式获取源码，然后使用 `crychic.packages.${system}.crychic` 或 `crychic.overlays.default`。`stable` 可换成 `beta` 或 `canary`。

### fetchGit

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

### npins

用 [npins](https://github.com/andir/npins) 添加 GitHub pin：

```sh
npins add github crychic-dev crychic --branch stable
```

GitHub 的 tarball 已包含 commit 信息，无需传 `src`：

```nix
crychic = import (import ./npins).crychic { };
```

普通 Git pin 和启用 submodules 的 pin 不使用这种 tarball。请用 `builtins.fetchGit` 获取其 `revision`，并按上例作为 `src` 传入，否则得到的是没有版本信息的开发构建。

### 二进制缓存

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

或更新 npins pin：

```sh
npins update crychic
```

然后重新构建配置以使用新版本。

## 卸载

从配置中删除 input 和软件包，然后重新构建。
