{
  writeShellApplication,
  coreutils,
}:
writeShellApplication {
  name = "expired-builds";
  runtimeInputs = [ coreutils ];
  text = builtins.readFile ../../scripts/release/expired-builds;
}
