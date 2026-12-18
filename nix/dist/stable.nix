{
  runCommand,
  distribution,
}:
let
  inherit (distribution.x86_64-linux.unwrapped) version;
in
runCommand "crychic-${version}-packages"
  {
    inherit version;
    cask = ../../assets/contrib/homebrew/crychic.rb.in;
    ebuild = ../../assets/contrib/gentoo/crychic-bin.ebuild;
    dmg = "${distribution.aarch64-darwin.dmg}/Crychic.dmg";
  }
  ''
    source ${./stable.sh}
  ''
