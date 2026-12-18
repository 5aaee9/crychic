{
  lib,
  writeShellApplication,
  coreutils,
  releaseFiles,
  crychic-unwrapped,
}:
writeShellApplication {
  name = "sign-updates";
  runtimeInputs = [
    coreutils
    crychic-unwrapped.nsgo
  ];
  derivationArgs.passthru = {
    artifacts = releaseFiles.updates;
  };
  text = ''
    if [[ $# != 3 ]]; then
      echo 'usage: sign-updates ASSETS NOTES.md HTTPS_RELEASE_PAGE' >&2
      exit 2
    fi
    if ${lib.boolToString crychic-unwrapped.versionInfo.development}; then
      echo 'Development builds have no commit to release: build a clean checkout' >&2
      exit 1
    fi
    assets=$(realpath -e -- "$1")
    notes=$(realpath -e -- "$2")
    stage=$(mktemp -d -- "$assets/.updates.XXXXXXXX")
    trap 'rm -rf -- "$stage"' EXIT

    packages=()
    add() {
      if [[ ! -s "$assets/$2" || ! -f "$assets/$2" ]]; then
        echo "Missing or empty package: $assets/$2" >&2
        exit 1
      fi
      ln -s -- "$assets/$2" "$stage/$2"
      packages+=("$1=$stage/$2")
    }
    ${lib.concatMapStringsSep "
    " (
      a: "add ${lib.escapeShellArg a.target} ${lib.escapeShellArg a.file}"
    ) releaseFiles.updates}

    manifest="$stage/nsgo-update.yaml"
    nsgo sign updates -o "$manifest" -name Crychic \
      -version ${crychic-unwrapped.version} \
      -build-number ${crychic-unwrapped.versionInfo.buildNumber} \
      -release-channel ${lib.escapeShellArg crychic-unwrapped.versionInfo.channel} \
      -page "$3" -release-notes "$notes" "''${packages[@]}"

    # Feed assembly verifies the signature and rehashes local packages and notes.
    nsgo sign feed -o "$stage/check.yaml" "$manifest"
    for file in "$stage"/nsgo-update-notes-*.md; do
      if [[ -f "$file" ]]; then mv -- "$file" "$assets/"; fi
    done
    mv -- "$manifest" "$assets/"
  '';
}
