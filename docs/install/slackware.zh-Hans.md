# Slackware

![Slackware](https://img.shields.io/badge/Slackware-555?logo=slackware)

x86_64, GTK ≥ 4.14.

## 软件源

追加到 `/etc/slackpkg/slackpkgplus.conf`:

```sh
REPOPLUS+=( crychic )
MIRRORPLUS['crychic']=https://updates.crychic.moe/slackware/stable/
```

```sh
sudo slackpkg update gpg
sudo slackpkg update
sudo slackpkg install crychic
```

如需测试版或 Canary，将 `stable` 替换为 `beta` 或 `canary`。

## 从 Releases 安装

从 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下载最新稳定版的 `crychic-<ver>-x86_64-1.txz`。 请按下载的文件名替换命令中的占位符。

```sh
sudo upgradepkg --install-new crychic-1.2.3-x86_64-1.txz
```

更新时重复以上步骤。卸载：

```sh
sudo removepkg crychic
```
