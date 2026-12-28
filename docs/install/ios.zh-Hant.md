# iOS

![iOS](https://img.shields.io/badge/iOS-555?logo=apple)

需要 iOS 或 iPadOS 15 或更新版本。

## AltStore 與 SideStore

Crychic 沒有上架 App Store。[AltStore](https://altstore.io) Classic 與 [SideStore](https://sidestore.io) 會用你的 Apple ID 為它簽署並安裝。在 iPhone 或 iPad 上開啟你所用商店對應的連結，加入 Crychic 來源，再從中安裝 Crychic：

[![加入 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/stable.json)
[![加入 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/stable.json)

<details>
<summary>手動加入</summary>

把這個網址貼到商店的加入來源畫面：

```
https://updates.crychic.moe/altstore/stable.json
```

</details>

如需 Beta 或 Canary，改為加入對應的來源：

<details>
<summary>Beta</summary>

[![加入 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/beta.json)
[![加入 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/beta.json)

```
https://updates.crychic.moe/altstore/beta.json
```

</details>

<details>
<summary>Canary</summary>

[![加入 AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/canary.json)
[![加入 SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/canary.json)

```
https://updates.crychic.moe/altstore/canary.json
```

</details>

所有通道共用同一個 App，同一時間只能安裝其中一個。

使用免費 Apple ID 時，已安裝的 App 若未經商店重新簽署，7 天後就會失效，而且以這種方式最多只能安裝 3 個 App。Crychic 與它的分享延伸功能會佔用這類帳號每週可註冊的 10 個 App ID 中的 2 個。

## IPA

從 [Releases](https://github.com/crychic-dev/crychic/releases) 下載 `crychic-<ver>-ios-aarch64.ipa`，其中 `<ver>` 是版本號，再用能以你的 Apple ID 簽署的工具安裝。

## 更新

在 AltStore 或 SideStore 中從來源更新。

## 解除安裝

從主畫面移除 Crychic。
