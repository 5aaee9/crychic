# 其他 Linux

[English](linux.md) · [简体中文](linux.zh-Hans.md)

從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載。`<ver>` 是版本號，`<arch>` 是 `x86_64` 或 `aarch64`。

## AppImage

```sh
chmod +x crychic-<ver>-linux-<arch>.AppImage
./crychic-<ver>-linux-<arch>.AppImage
```

AppImage 會自行更新，在「賬號與設定 → 關於 → 更新頻道」中選擇穩定版、測試版或 Canary。解除安裝時刪除該檔案即可。

## 壓縮檔

解壓縮 `crychic-<ver>-linux-<arch>.tar.gz` 後執行 `bin/crychic`。

壓縮檔不會自行更新，請從 Releases 下載新版本。解除安裝時刪除該資料夾即可。
