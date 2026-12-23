# macOS

![macOS](https://img.shields.io/badge/macOS-555?logo=apple)

僅支援 Apple 晶片。從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-darwin-aarch64.dmg`，`<ver>` 為版本號。

開啟 dmg，將 Crychic 拖入「應用程式」。此應用程式未經公證；若 macOS 阻止開啟，請執行：

```sh
xattr -dr com.apple.quarantine /Applications/Crychic.app
```

## Homebrew Cask

```sh
brew install --cask crychic-dev/tap/crychic
```

其他更新頻道請安裝 `crychic-dev/tap/crychic@beta` 或 `crychic-dev/tap/crychic@canary`。同一時間只能安裝一個頻道的版本。

解除安裝請執行 `brew uninstall --cask crychic`

## nix-darwin

按 [NixOS / Nix](nixos.zh-Hant.md#使用-flakes) 新增 flake input，然後在 nix-darwin 設定中加入套件：

```nix
environment.systemPackages = [ inputs.crychic.packages.aarch64-darwin.crychic ];
```

重新建置後，應用程式位於 `/Applications/Nix Apps/Crychic.app`。二進位快取只有 Linux 版本，因此套件會在本機建置。

更新請執行 `nix flake update crychic` 並重新建置。解除安裝請刪除該套件並重新建置。

如果已安裝 Homebrew，也可以讓 nix-darwin 管理 cask：

```nix
homebrew = {
  enable = true;
  casks = [ "crychic-dev/tap/crychic" ];
};
```

## 更新

Crychic 支援自行更新，可在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。

透過 Nix 安裝的副本隨 Nix 設定更新，見 [nix-darwin](#nix-darwin)。

## 解除安裝

將 Crychic 從「應用程式」移到廢紙簍。
