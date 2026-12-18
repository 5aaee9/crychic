# crychic-vm: start a scenario's dev driver in the background and reach its
# VMs. Each checkout gets its own instance unless --instance names one.
{
  lib,
  stdenv,
  writeShellApplication,
  coreutils,
  util-linux,
  git,
  go,
  jq,
  openssh,
  systemd,
}:

writeShellApplication {
  name = "crychic-vm";
  meta.description = "Run Crychic scenarios in NixOS VMs";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    coreutils
    util-linux
    git
    go
    jq
    openssh
  ];
  text = ''
    system=${stdenv.hostPlatform.system}
    sshProxy=${systemd}/lib/systemd/systemd-ssh-proxy
    usageFile=${./usage.txt}
    ${builtins.readFile ./cli.sh}
  '';
}
