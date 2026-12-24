{
  lib,
  runCommand,
  unwrapped,
  dmg,
}:
let
  inherit (unwrapped) version releasePrefix;
  inherit (unwrapped.versionInfo) channel shortVersion buildNumber;
  allChannels = [
    ""
    "beta"
    "canary"
  ];
  targetChannels =
    if channel == "" then
      allChannels
    else if channel == "beta" then
      [
        "beta"
        "canary"
      ]
    else
      [ channel ];
  tokenFor = name: "crychic" + lib.optionalString (name != "") "@${name}";
  conflictsFor =
    ch:
    lib.concatMapStringsSep ",\n    " (name: "\"${name}\"") (map tokenFor (lib.remove ch allChannels));
  directory =
    if channel == "canary" then
      "https://updates.crychic.moe/canary/${version}"
    else
      "https://updates.crychic.moe/m/https://github.com/crychic-dev/crychic/releases/download/v${version}";
  renderCask =
    ch:
    let
      token = tokenFor ch;
      conflicts = conflictsFor ch;
    in
    ''
      substitute ${../../assets/contrib/homebrew/crychic.rb.in} "$out/${token}.rb" \
        --subst-var-by token ${lib.escapeShellArg token} \
        --subst-var shortVersion --subst-var buildNumber \
        --subst-var hash --subst-var url \
        --subst-var-by conflicts ${lib.escapeShellArg conflicts}
    '';
in
runCommand "crychic-${version}-cask"
  {
    inherit shortVersion buildNumber;
    url = "${directory}/${releasePrefix}.dmg";
  }
  ''
    hash=$(sha256sum ${dmg}/Crychic.dmg | cut -d' ' -f1)
    export hash
    mkdir $out
    ${lib.concatMapStringsSep "\n" renderCask targetChannels}
  ''
