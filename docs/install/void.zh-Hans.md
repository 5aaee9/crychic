# Void Linux

![Void Linux](https://img.shields.io/badge/Void_Linux-555?logo=voidlinux)

glibc: `x86_64` / `aarch64`.

## 软件源

```sh
sudo mkdir -p /etc/xbps.d
echo 'repository=https://updates.crychic.moe/xbps/stable' | sudo tee /etc/xbps.d/crychic.conf
sudo xbps-install -S crychic
```

如需测试版或 Canary，将 `stable` 替换为 `beta` 或 `canary`。

## 从 Releases 安装

从 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下载最新稳定版的 `crychic-<ver>_1.<arch>.xbps`。 请按下载的文件名替换命令中的占位符。

```sh
xbps-rindex -a crychic-1.2.3_1.x86_64.xbps
sudo xbps-install -R "$PWD" crychic
```

更新时重复以上步骤。卸载：

```sh
sudo xbps-remove crychic
```
