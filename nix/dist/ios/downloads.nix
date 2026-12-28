{
  lib,
  linkFarm,
  fetchurl,
  writeShellApplication,
  go_latest,
  jq,
  nsgo,
}:

# The native libraries nsgo would download while it builds, which the sandbox
# forbids. They are nsgo-media's FFmpeg: compiling it for iOS takes Apple's SDK.
# After an update of nsgo-media, run nix run .#update-crychic-ios-downloads.
linkFarm "crychic-ios-downloads" (
  lib.mapAttrs (sha256: url: fetchurl { inherit url sha256; }) (lib.importJSON ./downloads.json)
)
// {
  updateScript = writeShellApplication {
    name = "update-crychic-ios-downloads";
    runtimeInputs = [
      go_latest
      jq
      nsgo
    ];
    text = ''
      pins=$(nsgo fetch -target ios cmd/crychic)
      jq -Rn '[inputs | split("\t") | { (.[2]): .[1] }] | add' <<< "$pins" > nix/dist/ios/downloads.json
    '';
  };
}
