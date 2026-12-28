# iOS

![iOS](https://img.shields.io/badge/iOS-555?logo=apple)

Requires iOS or iPadOS 15 or later.

## AltStore and SideStore

Crychic is not on the App Store. [AltStore](https://altstore.io) Classic and [SideStore](https://sidestore.io) sign it with your Apple ID and install it. On your iPhone or iPad, open the link for the store you use to add the Crychic source, then install Crychic from it:

[![Add to AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/stable.json)
[![Add to SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/stable.json)

<details>
<summary>Add manually</summary>

Paste this address into the store's add source screen:

```
https://updates.crychic.moe/altstore/stable.json
```

</details>

For Beta or Canary, add that source instead:

<details>
<summary>Beta</summary>

[![Add to AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/beta.json)
[![Add to SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/beta.json)

```
https://updates.crychic.moe/altstore/beta.json
```

</details>

<details>
<summary>Canary</summary>

[![Add to AltStore](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/canary.json)
[![Add to SideStore](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/canary.json)

```
https://updates.crychic.moe/altstore/canary.json
```

</details>

All channels share one app, so only one can be installed at a time.

With a free Apple ID, an installed app expires after 7 days unless the store refreshes it, and at most 3 apps can be installed this way. Crychic and its share extension take 2 of the 10 App IDs such an account can register each week.

## IPA

Download `crychic-<ver>-ios-aarch64.ipa` from [Releases](https://github.com/crychic-dev/crychic/releases), where `<ver>` is the version, and install it with a tool that signs it with your Apple ID.

## Updates

AltStore and SideStore offer updates from the source.

## Uninstall

Remove Crychic from the Home Screen.
