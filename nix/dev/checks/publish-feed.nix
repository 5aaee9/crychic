{
  runCommand,
  publish-feed,
  crychic-unwrapped,
  yq-go,
}:
runCommand "crychic-publish-feed-check"
  {
    nativeBuildInputs = [
      publish-feed
      crychic-unwrapped.nsgo
      yq-go
    ];
  }
  ''
    NSGO_UPDATES_KEY=$(nsgo keygen -hybrid | sed -n 's/^secret: //p')
    export NSGO_UPDATES_KEY

    # release NAME VERSION BUILD [CHANNEL]: a signed manifest in NAME/.
    release() {
      mkdir "$1"
      echo "$1" > "$1/crychic.deb"
      nsgo sign updates -o "$1/nsgo-update.yaml" -name Crychic -version "$2" -build-number "$3" \
        -release-channel "''${4:-}" -page https://example.org "linux_x64:deb=$1/crychic.deb"
    }
    publish() {
      publish-feed "$1.yaml" "$2/nsgo-update.yaml" "https://example.org/$2/nsgo-update.yaml" "$1.yaml"
    }
    expect() {
      local want=$1 got=0
      shift
      "$@" || got=$?
      if [[ $got != "$want" ]]; then
        echo "Expected exit $want, got $got: $*" >&2
        exit 1
      fi
    }

    release r030 0.3.0 2027.101.0
    publish release r030
    release r022 0.2.2 2027.201.0
    expect 3 publish release r022
    release r031old 0.3.1 2026.1231.235959
    expect 1 publish release r031old
    release r031 0.3.1 2027.301.0
    publish release r031
    yq -e '[.releases[].version] | sort | join(",") == "0.3.0,0.3.1"' release.yaml

    release b040 0.4.0-beta.1 2027.401.0 beta
    publish beta b040
    release b040b 0.4.0-beta.2 2027.402.0 beta
    publish beta b040b
    release b031 0.3.1-beta.9 2027.403.0 beta
    expect 3 publish beta b031

    release c1 canary-20270501.000000-aaaaaaa 2027.501.0 canary
    publish canary c1
    expect 1 publish canary c1
    release c2 canary-20270502.000000-bbbbbbb 2027.502.0 canary
    publish canary c2
    yq -e '[.releases[].build] | sort | join(",") == "2027.501.0,2027.502.0"' canary.yaml
    touch "$out"
  ''
