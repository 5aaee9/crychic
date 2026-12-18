# Slackware

![Slackware](https://img.shields.io/badge/Slackware-555?logo=slackware)

x86_64, GTK ≥ 4.14.

## Repository

Append to `/etc/slackpkg/slackpkgplus.conf`:

```sh
REPOPLUS+=( crychic )
MIRRORPLUS['crychic']=https://updates.crychic.moe/slackware/stable/
```

```sh
sudo slackpkg update gpg
sudo slackpkg update
sudo slackpkg install crychic
```

Replace `stable` with `beta` or `canary` for other channels.

## Package from Releases

Download `crychic-<ver>-x86_64-1.txz` from the latest stable [Releases](https://github.com/crychic-dev/crychic/releases/latest) page. Replace the placeholders with the downloaded filename’s version and architecture.

```sh
sudo upgradepkg --install-new crychic-1.2.3-x86_64-1.txz
```

Repeat for updates. To uninstall:

```sh
sudo removepkg crychic
```
