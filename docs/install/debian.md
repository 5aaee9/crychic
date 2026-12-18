# Debian / Ubuntu

![Debian](https://img.shields.io/badge/Debian-555?logo=debian) ![Ubuntu](https://img.shields.io/badge/Ubuntu-555?logo=ubuntu)

## Repository

```sh
sudo install -d /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/crychic.gpg https://updates.crychic.moe/apt/stable/crychic.gpg
sudo curl -fsSLo /etc/apt/sources.list.d/crychic.sources https://updates.crychic.moe/apt/stable/crychic.sources
sudo apt update
sudo apt install crychic
```

For Beta or Canary, replace `stable` with `beta` or `canary` in both URLs.

## Package from Releases

Download `crychic-<ver>-linux-<arch>.deb` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<arch>` is `x86_64` or `aarch64`, then:

```sh
sudo apt install ./crychic-<ver>-linux-<arch>.deb
```

## Updates

Run `sudo apt upgrade`. Crychic also updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

```sh
sudo apt remove crychic
sudo rm /etc/apt/sources.list.d/crychic.sources /etc/apt/keyrings/crychic.gpg
```
