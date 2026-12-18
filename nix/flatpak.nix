{
  runCommand,
  appstream,
  unwrapped,
}:

let
  appID = unwrapped.metainfoID;
  arch = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
in
runCommand "crychic-flatpak-${unwrapped.version}-${arch}" { } ''
  root="$out/files"
  ${(unwrapped.linuxFiles appID).install}
  info="$root/share/app-info"
  ${appstream}/bin/appstreamcli compose --prefix=/ --origin=${appID} --image-format=png \
    --data-dir="$info/xmls" --icons-dir="$info/icons" "$root"
  test -s "$info/xmls/${appID}.xml.gz"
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
