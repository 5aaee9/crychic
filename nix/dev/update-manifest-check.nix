{
  lib,
  runCommand,
  sign-updates,
  distribution,
  yq-go,
  crychic-unwrapped,
}:
let
  # A clean commit, which the sandbox's source has not.
  release =
    p:
    p.override {
      sourceInfo = {
        lastModifiedDate = "20270101000000";
        shortRev = "3fb3e75";
      };
    };
  unwrapped = release crychic-unwrapped;
  sign = sign-updates.override {
    crychic-unwrapped = unwrapped;
    distribution = lib.mapAttrs (_: release) distribution;
  };
in
runCommand "crychic-update-manifest-check"
  {
    nativeBuildInputs = [
      sign
      unwrapped.nsgo
      yq-go
    ];
  }
  ''
    mkdir assets
    export prefix=crychic-${unwrapped.version}
    for file in "$prefix"-{linux-{x86_64,aarch64}.deb,windows-{x86_64,aarch64}.exe,darwin-aarch64.dmg}; do
      echo "$file" > "assets/$file"
    done
    echo 'Release notes' > notes.md
    NSGO_UPDATES_KEY=$(nsgo keygen -hybrid | sed -n 's/^secret: //p')
    export NSGO_UPDATES_KEY
    sign-updates assets notes.md https://example.org/release
    cd assets
    yq -e '
      .version == "${unwrapped.version}" and
      .build == "${unwrapped.versionInfo.buildNumber}" and
      (.channel // "") == "${unwrapped.versionInfo.channel}" and
      (.targets | length) == 5 and
      .targets.windows_x64[0].url == (strenv(prefix) + "-windows-x86_64.exe") and
      .targets.windows_x64[0].kind == "exe" and
      .targets.windows_arm64[0].url == (strenv(prefix) + "-windows-aarch64.exe") and
      .targets.windows_arm64[0].kind == "exe" and
      .targets.linux_x64[0].url == (strenv(prefix) + "-linux-x86_64.deb") and
      .targets.linux_x64[0].kind == "deb" and
      .targets.linux_arm64[0].url == (strenv(prefix) + "-linux-aarch64.deb") and
      .targets.linux_arm64[0].kind == "deb" and
      .targets.macos_arm64[0].url == (strenv(prefix) + "-darwin-aarch64.dmg") and
      .targets.macos_arm64[0].kind == "dmg"
    ' nsgo-update.yaml
    cp nsgo-update.yaml original.yaml
    mv "$prefix-windows-x86_64.exe" missing.exe
    if sign-updates . ../notes.md https://example.org/release; then exit 1; fi
    cmp original.yaml nsgo-update.yaml
    touch "$out"
  ''
