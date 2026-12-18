# Arch Linux

[简体中文](arch.zh-Hans.md) · [繁體中文](arch.zh-Hant.md)

Download from [Releases](https://github.com/crychic-dev/crychic/releases). `<ver>` is the version, `<arch>` is `x86_64` or `aarch64`.

Install the prebuilt package:

```sh
sudo pacman -U crychic-<ver>-linux-<arch>.pkg.tar.gz
```

Or build from the `PKGBUILD` attached to the release with `makepkg -si`.

## Updates

Crychic updates itself. Choose Stable, Beta or Canary under Account & Settings → About → Update Channel.

## Uninstall

```sh
sudo pacman -R crychic
```
