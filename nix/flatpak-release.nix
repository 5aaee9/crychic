{
  writeShellApplication,
  awscli2,
  coreutils,
  findutils,
  flatpak,
  gawk,
  gnupg,
  gnutar,
  ostree,
  publish-flatpak,
  crychic-unwrapped,
  crychic-flatpak-x86_64-linux,
  crychic-flatpak-aarch64-linux,
}:
let
  inherit (crychic-unwrapped) versionInfo metainfoID;
in
writeShellApplication {
  name = "flatpak-release";
  runtimeInputs = [
    awscli2
    coreutils
    findutils
    flatpak
    gawk
    gnupg
    gnutar
    ostree
    publish-flatpak
  ];
  text = ''
    if [[ $# != 1 || ! $1 =~ ^(check|publish)$ ]]; then
      echo 'usage: flatpak-release check|publish' >&2
      exit 2
    fi
    app=${metainfoID}
    branch=${if versionInfo.channel == "" then "stable" else versionInfo.channel}
    build=${versionInfo.buildNumber}
    url=https://updates.crychic.moe/flatpak/
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    export GNUPGHOME=$work/gpg LC_ALL=C
    mkdir -m700 gpg

    export_trees() {
      publish-flatpak repo "$branch" "$key" ${crychic-flatpak-x86_64-linux} ${crychic-flatpak-aarch64-linux}
    }
    verify() {
      local arch ref
      export FLATPAK_USER_DIR=$work/$1
      if [[ $2 != update ]]; then
        flatpak --user remote-add --gpg-import=public.gpg crychic "$2"
      fi
      for arch in x86_64 aarch64; do
        ref=app/$app/$arch/$branch
        if [[ $2 == update ]]; then
          flatpak --user update --noninteractive --no-deps --no-related --arch="$arch" "$ref"
        else
          flatpak --user install --noninteractive --no-deps --no-related --arch="$arch" crychic "$ref"
        fi
        test "$(flatpak --user info --arch="$arch" --show-commit "$ref")" = "$(<"repo/refs/heads/$ref")"
      done
    }
    if [[ $1 == check ]]; then
      key=test@example.invalid
      gpg --batch --passphrase "" --quick-gen-key "CI <$key>" ed25519 sign 1d
      gpg --export "$key" >public.gpg
      export_trees
      verify client "file://$work/repo"
      export_trees
      verify client update
      exit 0
    fi

    [[ $build != 0 ]] || { echo 'Cannot publish a development build' >&2; exit 1; }
    : "''${GPG_PRIVATE_KEY:?}" "''${GPG_PASSPHRASE:?}"
    export -n GPG_PRIVATE_KEY GPG_PASSPHRASE
    echo allow-preset-passphrase >gpg/gpg-agent.conf
    gpg --batch --import <<<"$GPG_PRIVATE_KEY"
    unset GPG_PRIVATE_KEY
    gpg --with-colons --list-secret-keys >keys
    key=$(awk -F: '$1 == "fpr" {print $10; exit}' keys)
    test -n "$key"
    while read -r grip; do
      printf %s "$GPG_PASSPHRASE" | gpg-preset-passphrase --preset "$grip"
    done < <(awk -F: '$1 == "grp" {print $10}' keys)
    unset GPG_PASSPHRASE
    gpg --export "$key" >public.gpg

    remote="s3://''${R2_BUCKET:?}/flatpak"
    s3() { aws --endpoint-url "''${R2_ENDPOINT:?}" s3 "$@" --only-show-errors; }
    put() { s3 cp --cache-control no-cache "$1" "$remote/$2"; }
    save_checkpoint() {
      tar -cf publisher.tar state repo/config repo/refs/heads repo/summary* repo/summaries
      put publisher.tar publisher.tar
    }
    mkdir -p state/builds
    touch before state/retired
    # Restore all mutable metadata from one checkpoint, never from a partial upload.
    checkpoint=$(aws --endpoint-url "$R2_ENDPOINT" s3api list-objects-v2 --bucket "$R2_BUCKET" \
      --prefix flatpak/publisher.tar --query 'Contents[0].Key' --no-paginate --output text)
    if [[ $checkpoint == flatpak/publisher.tar ]]; then
      s3 cp "$remote/publisher.tar" publisher.tar
      tar -xf publisher.tar
      test "$(<state/key)" = "$key" || { echo 'Flatpak signing key changed' >&2; exit 1; }
      if [[ -f state/builds/$branch ]]; then
        previous=$(<"state/builds/$branch")
        if ! printf '%s\n' "$previous" "$build" | sort -VC; then
          echo "Skipping older $branch build $build"
          exit 0
        fi
      fi
      ostree init --repo=repo --mode=archive
      s3 sync "$remote/objects/" repo/objects/
      # Grace-period objects aren't part of this snapshot, even on a retry.
      while read -r path _; do
        [[ $path =~ ^repo/(objects/[0-9a-f]{2}/|summaries/)[0-9a-f][a-z0-9.-]+$ ]]
        rm -f -- "$path"
      done <state/retired
      find repo/objects repo/summaries -type f | sort >before
      ostree fsck --repo=repo
    elif [[ $checkpoint == None ]]; then
      test "$(aws --endpoint-url "$R2_ENDPOINT" s3api list-objects-v2 --bucket "$R2_BUCKET" \
        --prefix flatpak/summary --query 'Contents[0].Key' --no-paginate --output text)" = None
      echo "$key" >state/key
    else
      exit 1
    fi
    if [[ ''${previous:-} != "$build" ]]; then
      export_trees
      echo "$build" >"state/builds/$branch"
    fi
    verify local "file://$work/repo"

    # Date objects when they become unreachable, not when they were first uploaded.
    now=$(date +%s)
    find repo/objects repo/summaries -type f | sort >after
    comm -23 before after >removed
    awk -v now="$now" 'FILENAME=="after" {live[$1]=1;next}
      !live[$1] && !seen[$1]++ {print $1, (NF==2 ? $2 : now)}' after state/retired removed >pending
    mv pending state/retired
    s3 sync --size-only --cache-control 'public, max-age=31536000, immutable' repo/objects/ "$remote/objects/"
    s3 cp --recursive --cache-control no-cache repo/summaries/ "$remote/summaries/"
    save_checkpoint
    put repo/config config
    s3 cp --recursive --cache-control no-cache repo/refs/heads/ "$remote/refs/heads/"
    for file in summary.sig summary summary.idx.sig summary.idx; do put "repo/$file" "$file"; done
    {
      echo "Url=$url"
      echo 'RuntimeRepo=https://dl.flathub.org/repo/flathub.flatpakrepo'
      echo "GPGKey=$(base64 -w0 public.gpg)"
    } >common
    { echo '[Flatpak Repo]'; echo 'Title=Crychic'; cat common; } >crychic.flatpakrepo
    put crychic.flatpakrepo crychic.flatpakrepo
    for file in state/builds/*; do
      name=''${file##*/}
      {
        echo '[Flatpak Ref]'
        echo "Name=$app"
        echo "Branch=$name"
        echo 'IsRuntime=false'
        echo 'SuggestRemoteName=crychic'
        cat common
      } >"$name.flatpakref"
      put "$name.flatpakref" "$name.flatpakref"
    done
    verify public "$url"
    cutoff=$((now - 48 * 3600))
    awk -v cutoff="$cutoff" '$2 <= cutoff {print $1}' state/retired >expired
    if [[ -s expired ]]; then
      while read -r path; do
        s3 rm "$remote/''${path#repo/}"
      done <expired
      awk -v cutoff="$cutoff" '$2 > cutoff' state/retired >pending
      mv pending state/retired
      save_checkpoint
    fi
  '';
}
