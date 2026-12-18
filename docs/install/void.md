# Void Linux

![Void Linux](https://img.shields.io/badge/Void_Linux-555?logo=voidlinux)

glibc: `x86_64` / `aarch64`.

## Repository

```sh
sudo mkdir -p /etc/xbps.d
echo 'repository=https://updates.crychic.moe/xbps/stable' | sudo tee /etc/xbps.d/crychic.conf
sudo xbps-install -S crychic
```

Replace `stable` with `beta` or `canary` for other channels.

## Package from Releases

Download `crychic-<ver>_1.<arch>.xbps` from the latest stable [Releases](https://github.com/crychic-dev/crychic/releases/latest) page. Replace the placeholders with the downloaded filename’s version and architecture.

```sh
xbps-rindex -a crychic-1.2.3_1.x86_64.xbps
sudo xbps-install -R "$PWD" crychic
```

Repeat for updates. To uninstall:

```sh
sudo xbps-remove crychic
```
