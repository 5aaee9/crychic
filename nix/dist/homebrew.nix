{
  lib,
  runCommand,
  unwrapped,
  dmg,
}:
let
  inherit (unwrapped) version releasePrefix;
  inherit (unwrapped.versionInfo) channel shortVersion buildNumber;
  tokenFor = name: "crychic" + lib.optionalString (name != "") "@${name}";
  token = tokenFor channel;
  # Every channel installs the same Crychic.app.
  conflicts = map tokenFor (
    lib.remove channel [
      ""
      "beta"
      "canary"
    ]
  );
  directory =
    if channel == "canary" then
      "https://updates.crychic.moe/canary/${version}"
    else
      "https://updates.crychic.moe/m/https://github.com/crychic-dev/crychic/releases/download/v${version}";
in
runCommand "crychic-${version}-cask"
  {
    inherit token shortVersion buildNumber;
    url = "${directory}/${releasePrefix}.dmg";
    conflicts = lib.concatMapStringsSep ",\n    " (name: "\"${name}\"") conflicts;
  }
  ''
    hash=$(sha256sum ${dmg}/Crychic.dmg | cut -d' ' -f1)
    export hash
    mkdir $out
    substitute ${../../assets/contrib/homebrew/crychic.rb.in} "$out/$token.rb" \
      --subst-var token --subst-var shortVersion --subst-var buildNumber \
      --subst-var hash --subst-var url --subst-var conflicts
  ''
