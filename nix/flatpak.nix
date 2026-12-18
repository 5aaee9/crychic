{
  runCommand,
  unwrapped,
}:

let
  appID = unwrapped.metainfoID;
  arch = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
in
runCommand "crychic-flatpak-${unwrapped.version}-${arch}" { } ''
  root="$out/files"
  ${(unwrapped.linuxFiles appID).install}
  cat > "$out/metadata" <<'EOF'
  [Application]
  name=${appID}
  runtime=org.gnome.Platform/${arch}/51
  command=crychic

  [Context]
  shared=network;ipc;
  sockets=wayland;fallback-x11;pulseaudio;
  devices=dri;
  EOF
''
