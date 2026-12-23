# shellcheck shell=bash
: "${key:?}" "${work:?}" "${branch:?}" "${build:?}"
gpg --export "$key" >apt/crychic.gpg
gpg --armor --export "$key" >rpm/crychic.asc
cp rpm/crychic.asc arch/crychic.asc
(
  cd apt || exit
  apt-ftparchive packages pool >Packages
  gzip -n -c Packages >Packages.gz
  apt-ftparchive -o APT::FTPArchive::Release::Acquire-By-Hash=yes release . >../Release
  for bits in 256 512; do
    mkdir -p "by-hash/SHA$bits"
    for file in Packages Packages.gz; do
      sum=$("sha${bits}sum" "$file")
      ln "$file" "by-hash/SHA$bits/${sum%% *}"
    done
  done
  gpg --batch -u "$key" --clearsign -o InRelease ../Release
  gpg --verify InRelease
)

rpmsign --define "_openpgp_sign_id $key" --addsign rpm/packages/*.rpm
rpmkeys --dbpath "$work/db" --import rpm/crychic.asc
rpmkeys --dbpath "$work/db" --checksig rpm/packages/*.rpm
# Re-signing a retry changes the package checksum. Keep old indexes usable.
for file in rpm/packages/*.rpm; do
  sum=$(sha256sum "$file")
  mv "$file" "${file%.rpm}-${sum%% *}.rpm"
done
createrepo_c rpm
gpg --batch -u "$key" --armor --detach-sign rpm/repodata/repomd.xml
gpg --verify rpm/repodata/repomd.xml.asc rpm/repodata/repomd.xml
for cpu in x86_64 aarch64; do
  for file in "arch/$cpu"/*.pkg.tar.gz; do
    gpg --batch -u "$key" --detach-sign -o "$file.sig" "$file"
  done
  # R2 has no symlinks, so the database names repo-add links are uploaded as files.
  repo-add --sign --key "$key" "arch/$cpu/crychic.db.tar.gz" "arch/$cpu"/*.pkg.tar.gz
  for db in db files; do
    for ext in '' .sig; do
      rm "arch/$cpu/crychic.$db$ext"
      cp "arch/$cpu/crychic.$db.tar.gz$ext" "arch/$cpu/crychic.$db$ext"
    done
  done
done
aws_r2() { aws --endpoint-url "${R2_ENDPOINT:?}" "$@"; }
bucket=s3://${R2_BUCKET:?}
put() { aws_r2 s3 cp --only-show-errors --cache-control no-cache "$1" "$bucket/${1%%/*}/$branch/${1#*/}"; }
prune_repo() {
  local repo=$1 keep=3 path
  aws_r2 s3api list-objects-v2 --bucket "$R2_BUCKET" --prefix "$repo/$branch/" \
    --query 'Contents[].[LastModified,Key]' --output text >"listing-$repo"
  # Older builds are never published, so upload order is build order.
  sort -r "listing-$repo" | awk -F '\t' -v keep="$keep" '
    match($2, /\/crychic-(.+)[-.](x86_64|aarch64|amd64|arm64)[-.]/, name) {
      if (!(name[1] in rank)) rank[name[1]] = ++builds
      if (rank[name[1]] > keep) print $2
    }' >"expired-$repo"
  while read -r path; do
    aws_r2 s3 rm --only-show-errors "$bucket/$path"
  done <"expired-$repo"
}
publish_repo() {
  local repo=$1 marker found last signer
  local identity=$key
  if [[ $repo == xbps ]]; then identity=$xbps_signer; fi
  marker=$repo/$branch/build
  found=$(aws_r2 s3api list-objects-v2 --bucket "$R2_BUCKET" --prefix "$marker" --query 'Contents[0].Key' --no-paginate --output text)
  if [[ $found == "$marker" ]]; then
    aws_r2 s3 cp --only-show-errors "$bucket/$marker" "previous-$repo"
    read -r last signer <"previous-$repo"
    [[ $signer == "$identity" ]] || {
      echo "$repo signing key changed" >&2
      return 1
    }
    if ! printf '%s\n' "$last" "$build" | sort -VC; then
      echo "Skipping older $repo $branch build $build"
      return 0
    fi
  fi
  # Upload packages and metadata first so indexes never point to missing files.
  if [[ $repo == scoop ]]; then
    if [[ $branch == canary ]]; then
      for file in scoop/*.exe; do put "$file"; done
    fi
    put scoop/crychic.json
  elif [[ $repo == slackware ]]; then
    for file in slackware/GPG-KEY slackware/*.txz* slackware/*.txt slackware/PACKAGES.TXT slackware/CHECKSUMS.md5{.asc,}; do put "$file"; done
  elif [[ $repo == xbps ]]; then
    for file in xbps/*.xbps* xbps/*-repodata; do put "$file"; done
  elif [[ $repo == apt ]]; then
    aws_r2 s3 cp --recursive --only-show-errors --cache-control no-cache \
      apt "$bucket/apt/$branch" --exclude "InRelease"
    put apt/InRelease
  elif [[ $repo == arch ]]; then
    aws_r2 s3 cp --recursive --only-show-errors --cache-control no-cache \
      arch "$bucket/arch/$branch" --exclude "*/crychic.db*" --exclude "*/crychic.files*"
    aws_r2 s3 cp --recursive --only-show-errors --cache-control no-cache \
      arch "$bucket/arch/$branch" --exclude "*" --include "*/crychic.db*" --include "*/crychic.files*"
  else
    aws_r2 s3 cp --recursive --only-show-errors --cache-control no-cache \
      rpm "$bucket/rpm/$branch" --exclude "repodata/repomd.xml*"
    put rpm/repodata/repomd.xml.asc
    put rpm/repodata/repomd.xml
  fi
  echo "$build $identity" >"$repo/build"
  put "$repo/build"
  prune_repo "$repo"
}
pids=()
repos=(apt rpm arch scoop slackware)
if [[ -n ${xbps_signer:-} ]]; then repos+=(xbps); fi
for repo in "${repos[@]}"; do
  publish_repo "$repo" &
  pids+=("$!")
done
status=0
for pid in "${pids[@]}"; do
  wait "$pid" || status=1
done
((status == 0))
