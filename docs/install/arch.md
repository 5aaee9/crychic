# Arch Linux

![Arch Linux](https://img.shields.io/badge/Arch_Linux-555?logo=archlinux)

## Repository

Trust the signing key, add the repository, then install:

```sh
curl -fsSLO https://updates.crychic.moe/arch/stable/crychic.asc
sudo pacman-key --add crychic.asc
sudo pacman-key --lsign-key "$(gpg --with-colons --show-keys crychic.asc | awk -F: '$1 == "fpr" {print $10; exit}')"
curl -fsSL https://updates.crychic.moe/arch/stable/crychic.conf | sudo tee -a /etc/pacman.conf
sudo pacman -Syu crychic
```

For Beta or Canary, replace `stable` with `beta` or `canary` in the URLs.

## Package from Releases

Download `crychic-<ver>-linux-<arch>.pkg.tar.gz` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<arch>` is `x86_64` or `aarch64`, then:

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

## AUR

```sh
paru -S crychic-git
```

## Updates

Run `sudo pacman -Syu`, or your AUR helper for `crychic-git`. The repository and Releases packages also update themselves. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

```sh
sudo pacman -R crychic
```

Then remove the `[crychic]` section from `/etc/pacman.conf`.
