# Fedora / openSUSE

![Fedora](https://img.shields.io/badge/Fedora-555?logo=fedora) ![openSUSE](https://img.shields.io/badge/openSUSE-555?logo=opensuse)

Fedora:

```sh
sudo curl -fsSLo /etc/yum.repos.d/crychic.repo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo dnf install crychic
```

openSUSE:

```sh
sudo zypper addrepo https://updates.crychic.moe/rpm/stable/crychic.repo
sudo zypper install crychic
```

For Beta or Canary, replace `stable` with `beta` or `canary` in the URL.

## Updates

Run `sudo dnf upgrade` or `sudo zypper update`.

## Uninstall

```sh
sudo dnf remove crychic && sudo rm /etc/yum.repos.d/crychic.repo
sudo zypper remove crychic && sudo zypper removerepo crychic-stable
```
