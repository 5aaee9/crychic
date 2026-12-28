# iOS

![iOS](https://img.shields.io/badge/iOS-555?logo=apple)

需要 iOS 或 iPadOS 15 或更高版本。

## AltStore 和 SideStore

Crychic 没有上架 App Store。[AltStore](https://altstore.io) Classic 和 [SideStore](https://sidestore.io) 会用你的 Apple ID 为它签名并安装。在 iPhone 或 iPad 上打开你所用商店对应的链接，添加 Crychic 源，再从中安装 Crychic：

[![添加到 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/stable.json)
[![添加到 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/stable.json)

<details>
<summary>手动添加</summary>

把这个地址粘贴到商店的添加源界面：

```
https://updates.crychic.moe/altstore/stable.json
```

</details>

如需 Beta 或 Canary，改为添加对应的源：

<details>
<summary>Beta</summary>

[![添加到 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/beta.json)
[![添加到 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/beta.json)

```
https://updates.crychic.moe/altstore/beta.json
```

</details>

<details>
<summary>Canary</summary>

[![添加到 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/canary.json)
[![添加到 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/canary.json)

```
https://updates.crychic.moe/altstore/canary.json
```

</details>

所有渠道共用同一个应用，同一时间只能安装其中一个。

使用免费 Apple ID 时，已安装的应用如果没有被商店续签，7 天后就会失效，而且以这种方式最多只能安装 3 个应用。Crychic 和它的分享扩展会占用这类账号每周可注册的 10 个 App ID 中的 2 个。

## IPA

从 [Releases](https://github.com/crychic-dev/crychic/releases) 下载 `crychic-<ver>-ios-aarch64.ipa`，其中 `<ver>` 是版本号，再用能以你的 Apple ID 签名的工具安装。

## 更新

在 AltStore 或 SideStore 中从源更新。

## 卸载

从主屏幕移除 Crychic。
