{
  runCommand,
  xbps,
  xz,
  distribution,
}:
let
  inherit (distribution.x86_64-linux.unwrapped) version versionInfo;
  windows = arch: distribution."${arch}-windows".setup;
  linux = arch: distribution."${arch}-linux".tarball;
in
runCommand "crychic-${version}-repositories"
  {
    nativeBuildInputs = [
      xbps
      xz
    ];
    inherit version;
    manifest = ../../assets/contrib/scoop/crychic.json.in;
    slackDesc = ../../assets/contrib/slackware/slack-desc;
    win64 = "${windows "x86_64"}/crychic-setup.exe";
    winArm = "${windows "aarch64"}/crychic-setup.exe";
    packageVersion = versionInfo.archVersion;
    scoopVersion = versionInfo.scoopVersion;
    canary = versionInfo.channel == "canary";
    linux64 = "${linux "x86_64"}/crychic.tar.gz";
    linuxArm = "${linux "aarch64"}/crychic.tar.gz";
  }
  ''
    source ${./repositories.sh}
  ''
