{
  writeShellApplication,
  coreutils,
  curl,
  dpkg,
  yq-go,
  crychic-unwrapped,
}:
writeShellApplication {
  name = "publish-feed";
  runtimeInputs = [
    coreutils
    curl
    dpkg
    yq-go
    crychic-unwrapped.nsgo
  ];
  text = ''
    if [[ $# != 4 ]]; then
      echo 'usage: publish-feed FEED_URL|FEED_FILE MANIFEST MANIFEST_URL OUT' >&2
      echo 'Exits 3 when the release is on an older version line and stays out of the feed.' >&2
      exit 2
    fi
    source=$1 manifest=$2 manifest_url=$3 out=$4
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT

    if [[ $source == https://* ]]; then
      status=$(curl -sS -o "$work/feed.yaml" -w '%{http_code}' -- "$source")
      case $status in
        200) ;;
        404) rm -f -- "$work/feed.yaml" ;;
        *)
          echo "Fetching $source returned HTTP $status" >&2
          exit 1
          ;;
      esac
    elif [[ -e $source ]]; then
      cp -- "$source" "$work/feed.yaml"
    fi

    build=$(yq -e '.build' "$manifest")
    version=$(yq -e '.version' "$manifest")
    channel=$(yq '.channel // ""' "$manifest")
    if [[ -e $work/feed.yaml ]]; then
      # Releases stay out of a feed that already offers a newer version line.
      if [[ $channel != canary ]]; then
        while read -r listed; do
          if ! dpkg --compare-versions "''${version/-beta./~beta.}" gt "''${listed/-beta./~beta.}"; then
            echo "$version is not newer than $listed in the feed: not offering it" >&2
            exit 3
          fi
        done < <(yq '(.releases // [.]) | .[].version' "$work/feed.yaml")
      fi
      newest=$(yq '(.releases // [.]) | .[].build' "$work/feed.yaml" | sort -V | tail -n 1)
      if [[ $newest == "$build" || $(printf '%s\n' "$newest" "$build" | sort -V | tail -n 1) != "$build" ]]; then
        echo "Build $build is not newer than the feed's $newest: commit again and retag" >&2
        exit 1
      fi
      cp -- "$work/feed.yaml" "$out"
    fi
    nsgo sign feed -o "$out" -keep 3 "$manifest=$manifest_url"
  '';
}
