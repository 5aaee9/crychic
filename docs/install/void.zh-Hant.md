# Void Linux

![Void Linux](https://img.shields.io/badge/Void_Linux-555?logo=voidlinux)

glibc: `x86_64` / `aarch64`.

## 軟體來源

```sh
sudo mkdir -p /etc/xbps.d
echo 'repository=https://updates.crychic.moe/xbps/stable' | sudo tee /etc/xbps.d/crychic.conf
sudo xbps-install -S crychic
```

如需測試版或 Canary，將 `stable` 換成 `beta` 或 `canary`。

## 從 Releases 安裝

從 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下載最新穩定版的 `crychic-<ver>_1.<arch>.xbps`。 請依下載的檔名替換指令中的預留位置。

```sh
xbps-rindex -a crychic-1.2.3_1.x86_64.xbps
sudo xbps-install -R "$PWD" crychic
```

更新時重複以上步驟。解除安裝：

```sh
sudo xbps-remove crychic
```
