# Fedora / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora：

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

openSUSE：

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

如需測試版或 Canary，將網址中的 `stable` 替換為 `beta` 或 `canary`。

## 更新

執行 `sudo dnf upgrade` 或 `sudo zypper update`。

## 解除安裝

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
