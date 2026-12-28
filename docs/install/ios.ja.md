# iOS

![iOS](https://img.shields.io/badge/iOS-555?logo=apple)

iOS または iPadOS 15 以降が必要です。

## AltStore と SideStore

Crychic は App Store にはありません。[AltStore](https://altstore.io) Classic と [SideStore](https://sidestore.io) が Apple ID で署名してインストールします。iPhone または iPad で使っているストアのリンクを開いて Crychic のソースを追加し、そこから Crychic をインストールしてください：

[![AltStore に追加](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/stable.json)
[![SideStore に追加](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/stable.json)

<details>
<summary>手動で追加</summary>

ストアのソース追加画面に次のアドレスを貼り付けてください：

```
https://updates.crychic.moe/altstore/stable.json
```

</details>

Beta や Canary を使う場合は、代わりにそのソースを追加してください：

<details>
<summary>Beta</summary>

[![AltStore に追加](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/beta.json)
[![SideStore に追加](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/beta.json)

```
https://updates.crychic.moe/altstore/beta.json
```

</details>

<details>
<summary>Canary</summary>

[![AltStore に追加](https://img.shields.io/badge/Add_to-AltStore-0f7d83?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=altstore://source?url=https://updates.crychic.moe/altstore/canary.json)
[![SideStore に追加](https://img.shields.io/badge/Add_to-SideStore-7c3aed?style=for-the-badge)](https://intradeus.github.io/http-protocol-redirector/?r=sidestore://source?url=https://updates.crychic.moe/altstore/canary.json)

```
https://updates.crychic.moe/altstore/canary.json
```

</details>

すべてのチャンネルは同じアプリを共有するため、同時にインストールできるのは 1 つだけです。

無料の Apple ID では、インストールしたアプリはストアが更新しない限り 7 日で期限切れになり、この方法でインストールできるアプリは最大 3 つです。Crychic と共有拡張機能は、そのアカウントが週に登録できる 10 個の App ID のうち 2 個を使います。

## IPA

[Releases](https://github.com/crychic-dev/crychic/releases) から `crychic-<ver>-ios-aarch64.ipa` をダウンロードし（`<ver>` はバージョン番号です）、Apple ID で署名できるツールでインストールしてください。

## アップデート

AltStore または SideStore でソースからアップデートしてください。

## アンインストール

ホーム画面から Crychic を削除してください。
