{
  writeShellApplication,
  coreutils,
  curl,
  dpkg,
  yq-go,
  crychic-unwrapped,
}:
writeShellApplication {
  name = "publish-feed";
  runtimeInputs = [
    coreutils
    curl
    dpkg
    yq-go
    crychic-unwrapped.nsgo
  ];
  text = builtins.readFile ../../scripts/release/publish-feed;
}
