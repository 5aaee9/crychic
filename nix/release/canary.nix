{
  lib,
  writeShellApplication,
  awscli2,
  coreutils,
  gnugrep,
  gnused,
  yq-go,
  sign-android,
  sign-updates,
  publish-feed,
  crychic-unwrapped,
  dist,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
in
writeShellApplication {
  name = "canary-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    awscli2
    coreutils
    gnugrep
    gnused
    yq-go
    sign-android
    sign-updates
    publish-feed
  ];
  text = ''
    if [[ $# == 1 && $1 == --print-path ]]; then
      echo "$0"
      exit 0
    fi
    if [[ $# != 3 || $1 != publish ]]; then
      echo 'usage: canary-release publish NOTES.md COMMIT_URL' >&2
      exit 2
    fi
    if ${lib.boolToString (versionInfo.channel != "canary" || versionInfo.development)}; then
      echo 'canary-release requires a clean canary commit' >&2
      exit 1
    fi
    notes=$(realpath -e -- "$2")
    commit_url=$3
    version=${lib.escapeShellArg version}
    feeds=''${FEEDS:?Set FEEDS}
    bucket="s3://''${R2_BUCKET:?Set R2_BUCKET}"
    aws_r2() { aws --endpoint-url "''${R2_ENDPOINT:?Set R2_ENDPOINT}" "$@"; }

    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    mkdir "$work/release-files"
    cp -L -- ${dist}/* "$work/release-files/"

    sign-android "$work/release-files"
    sign-updates "$work/release-files" "$notes" "$commit_url"
    (cd "$work/release-files" && sha256sum -- * >SHA256SUMS)
    publish-feed "$feeds/canary.yaml" "$work/release-files/nsgo-update.yaml" \
      "$feeds/canary/$version/nsgo-update.yaml" "$work/canary.yaml"

    # Packages first, so the feed never names a missing file.
    aws_r2 s3 cp --recursive --only-show-errors --cache-control 'public, max-age=31536000, immutable' \
      "$work/release-files" "$bucket/canary/$version/"
    aws_r2 s3 cp --only-show-errors --cache-control 'public, max-age=60' \
      "$work/canary.yaml" "$bucket/canary.yaml"

    # Drop the builds the feed no longer lists.
    listed=$(yq '(.releases // [.]) | .[].targets[][].url' "$work/canary.yaml" |
      sed -n "s|^$feeds/canary/\([^/]*\)/.*|\1|p" | sort -u)
    grep -qxF -- "$version" <<<"$listed"
    aws_r2 s3 ls "$bucket/canary/" | sed -n 's|^ *PRE \(.*\)/$|\1|p' | while read -r old; do
      if ! grep -qxF -- "$old" <<<"$listed"; then
        aws_r2 s3 rm --recursive --only-show-errors "$bucket/canary/$old/"
      fi
    done
  '';
}
