{
  lib,
  writeShellApplication,
  coreutils,
  distribution,
  crychic-unwrapped,
}:
writeShellApplication {
  name = "sign-updates";
  runtimeInputs = [
    coreutils
    crychic-unwrapped.nsgo
  ];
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
    add linux_x64:appimage ${distribution.x86_64-linux.releasePrefix}.AppImage
    add linux_arm64:appimage ${distribution.aarch64-linux.releasePrefix}.AppImage
    add linux_x64:deb ${distribution.x86_64-linux.releasePrefix}.deb
    add linux_arm64:deb ${distribution.aarch64-linux.releasePrefix}.deb
    add linux_x64:pacman ${distribution.x86_64-linux.releasePrefix}.pkg.tar.gz
    add linux_arm64:pacman ${distribution.aarch64-linux.releasePrefix}.pkg.tar.gz
    add windows_x64:setup ${distribution.x86_64-windows.releasePrefix}-setup.exe
    add windows_x64:exe ${distribution.x86_64-windows.releasePrefix}.exe.zst
    add windows_arm64:setup ${distribution.aarch64-windows.releasePrefix}-setup.exe
    add windows_arm64:exe ${distribution.aarch64-windows.releasePrefix}.exe.zst
    add macos_arm64:dmg ${distribution.aarch64-darwin.releasePrefix}.dmg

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
