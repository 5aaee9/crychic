{
  lib,
  writeShellApplication,
  writeText,
  runCommand,
  librsvg,
  apksigner,
  awscli2,
  coreutils,
  fdroidserver,
  gawk,
  jdk21_headless,
  jq,
  crychic-unwrapped,
  apk,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
  branch = if versionInfo.channel == "" then "stable" else versionInfo.channel;
  package = "${apk.unwrapped.releasePrefix}.apk";
  # Where the release uploaded the signed APK.
  source = if branch == "canary" then "canary/${version}" else "pkg/v${version}";
  homepage = "https://github.com/crychic-dev/crychic";

  # fdroidserver reads YAML, which JSON is.
  config = writeText "config.yml" (
    builtins.toJSON {
      repo_url = "https://updates.crychic.moe/fdroid/${branch}/repo";
      repo_name = "Crychic" + lib.optionalString (branch != "stable") " ${lib.toSentenceCase branch}";
      repo_description = "Crychic's ${branch} builds for Android.";
      repo_icon = "icon.png";
      archive_older = 0;
      keystore = "keystore.p12";
      repo_keyalias = "fdroid";
      keystorepass.env = "FDROID_KEYSTORE_PASSWORD";
      keypass.env = "FDROID_KEYSTORE_PASSWORD";
    }
  );
  metadata = writeText "${apk.appID}.yml" (
    builtins.toJSON {
      Name = "Crychic";
      Summary = "Matrix client";
      Description = "Crychic is a native Matrix client focused on predictable behaviour, end-to-end encryption, spaces, threads, and responsive message browsing.";
      Categories = [ "Internet" ];
      License = crychic-unwrapped.meta.license.spdxId;
      WebSite = homepage;
      SourceCode = homepage;
      IssueTracker = "${homepage}/issues";
      AllowedAPKSigningKeys = apk.certificate;
    }
  );
  icon = runCommand "crychic-fdroid-icon.png" { nativeBuildInputs = [ librsvg ]; } ''
    rsvg-convert -w 512 -h 512 ${../../assets/logo/crychic.svg} -o "$out"
  '';
in
writeShellApplication {
  name = "fdroid-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    apksigner
    awscli2
    coreutils
    fdroidserver
    gawk
    jdk21_headless
    jq
  ];
  text = ''
    if [[ $# == 1 && $1 == --print-path ]]; then
      echo "$0"
      exit 0
    fi
    if [[ $# != 1 || $1 != publish ]]; then
      echo 'usage: fdroid-release publish' >&2
      exit 2
    fi
    if ${lib.boolToString versionInfo.development}; then
      echo 'Cannot publish a development build' >&2
      exit 1
    fi
    build=${versionInfo.buildNumber}
    package=${lib.escapeShellArg package}
    remote=fdroid/${branch}
    bucket="s3://''${R2_BUCKET:?Set R2_BUCKET}"
    aws_r2() { aws --endpoint-url "''${R2_ENDPOINT:?Set R2_ENDPOINT}" "$@"; }

    umask 077
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    export HOME=$work LC_ALL=C.UTF-8
    : "''${FDROID_KEYSTORE_PASSWORD:?}"
    base64 -d <<<"''${FDROID_KEYSTORE:?}" >keystore.p12
    unset FDROID_KEYSTORE
    signer=$(keytool -exportcert -keystore keystore.p12 -storepass:env FDROID_KEYSTORE_PASSWORD -alias fdroid | sha256sum)
    signer=''${signer%% *}

    found=$(aws_r2 s3api list-objects-v2 --bucket "$R2_BUCKET" --prefix "$remote/build" \
      --query 'Contents[0].Key' --no-paginate --output text)
    if [[ $found == "$remote/build" ]]; then
      aws_r2 s3 cp --only-show-errors "$bucket/$remote/build" previous
      read -r last identity <previous
      if [[ $identity != "$signer" ]]; then
        echo 'F-Droid index key changed: clients would reject the repository' >&2
        exit 1
      fi
      if ! printf '%s\n' "$last" "$build" | sort -VC; then
        echo "Skipping older ${branch} build $build"
        exit 0
      fi
    fi

    mkdir -p repo/icons metadata
    install -m600 ${config} config.yml
    cp ${metadata} metadata/${apk.appID}.yml
    cp ${icon} repo/icons/icon.png

    # Keep the two builds before this one. The old index holds the dates they were added.
    aws_r2 s3api list-objects-v2 --bucket "$R2_BUCKET" --prefix "$remote/repo/crychic-" \
      --query 'Contents[].[LastModified,Key]' --output text >listing
    sort -r listing | awk -F '\t' -v new="$remote/repo/$package" \
      'NF == 2 && $2 != new && kept++ < 2 {print $2}' >kept
    while read -r path; do
      aws_r2 s3 cp --only-show-errors "$bucket/$path" repo/
    done <kept
    if [[ -s kept ]]; then
      aws_r2 s3 cp --only-show-errors "$bucket/$remote/repo/index-v2.json" repo/
    fi
    aws_r2 s3 cp --only-show-errors "$bucket/${source}/$package" repo/

    fdroid update
    # fdroid only warns about an APK it leaves out.
    jq -e --arg file "/$package" 'any(.packages[].versions[]; .file.name == $file)' repo/index-v2.json >/dev/null

    # Indexes follow the files they name.
    upload() {
      aws_r2 s3 sync --only-show-errors --cache-control no-cache \
        repo/ "$bucket/$remote/repo/" --exclude 'status/*' "$@"
    }
    upload --exclude 'index*' --exclude 'entry.*'
    upload --delete
    echo "$build $signer" >build
    aws_r2 s3 cp --only-show-errors --cache-control no-cache build "$bucket/$remote/build"
  '';
}
