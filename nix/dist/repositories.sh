# shellcheck shell=bash
: "${out:?}" "${version:?}" "${scoopVersion:?}" "${win64:?}" "${winArm:?}" "${manifest:?}" "${linux64:?}" "${linuxArm:?}" "${packageVersion:?}" "${slackDesc:?}"
mkdir "$out"
cd "$out" || exit
repo=https://github.com/crychic-dev/crychic
url=$repo/releases/download/v$version/crychic-$version
if [[ -n $canary ]]; then
  url=https://updates.crychic.moe/scoop/canary/crychic-$version
  cp "$win64" "crychic-$version-windows-x86_64-setup.exe"
  cp "$winArm" "crychic-$version-windows-aarch64-setup.exe"
fi
sha() { sha256sum "$1" | cut -d' ' -f1; }

substitute "$manifest" crychic.json --subst-var-by version "$scoopVersion" --subst-var repo --subst-var-by url "$url" \
  --subst-var-by win64 "$(sha "$win64")" --subst-var-by winArm "$(sha "$winArm")"

for arch in x86_64 aarch64; do
  archive=$linux64
  if [[ $arch == aarch64 ]]; then archive=$linuxArm; fi
  root=$TMPDIR/$arch
  mkdir -p "$root/usr"
  tar -xzf "$archive" -C "$root/usr" --strip-components=1
  xbps-create --compression xz -A "$arch" -n "crychic-${packageVersion}_1" -s 'Matrix client' \
    -H "$repo" -l 'AGPL-3.0-or-later, GPL-3.0-or-later, LGPL-2.1-or-later' \
    -D 'glibc>=0 gtk4>=4.14 hicolor-icon-theme>=0 libdrm>=0 libva>=2.21' "$root"
done

cd "$TMPDIR/x86_64" || exit
mkdir install
cp "$slackDesc" install/slack-desc
tar --sort=name --mtime="@$SOURCE_DATE_EPOCH" --owner=0 --group=0 \
  -cJf "$out/crychic-$packageVersion-x86_64-1.txz" usr install
