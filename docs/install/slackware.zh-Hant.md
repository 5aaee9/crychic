# Slackware

![Slackware](https://img.shields.io/badge/Slackware-555?logo=slackware)

x86_64, GTK ≥ 4.14.

## 軟體來源

加到 `/etc/slackpkg/slackpkgplus.conf`:

```sh
REPOPLUS+=( crychic )
MIRRORPLUS['crychic']=https://updates.crychic.moe/slackware/stable/
```

```sh
sudo slackpkg update gpg
sudo slackpkg update
sudo slackpkg install crychic
```

如需測試版或 Canary，將 `stable` 換成 `beta` 或 `canary`。

## 從 Releases 安裝

從 [Releases](https://github.com/crychic-dev/crychic/releases/latest) 下載最新穩定版的 `crychic-<ver>-x86_64-1.txz`。 請依下載的檔名替換指令中的預留位置。

```sh
sudo upgradepkg --install-new crychic-1.2.3-x86_64-1.txz
```

更新時重複以上步驟。解除安裝：

```sh
sudo removepkg crychic
```
