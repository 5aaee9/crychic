# shellcheck shell=bash
: "${out:?}" "${version:?}" "${dmg:?}" "${cask:?}" "${ebuild:?}"
mkdir "$out"
cd "$out" || exit
repo=https://github.com/crychic-dev/crychic
url=$repo/releases/download/v$version/crychic-$version
hash=$(sha256sum "$dmg" | cut -d' ' -f1)
substitute "$cask" crychic.rb --subst-var version --subst-var repo --subst-var-by url "$url" --subst-var-by hash "$hash"
cp "$ebuild" "crychic-bin-$version.ebuild"
