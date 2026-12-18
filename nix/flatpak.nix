{
  runCommand,
  gnutar,
  gzip,
  unwrapped,
}:

let
  app = unwrapped.override { appID = unwrapped.metainfoID; };
  arch = app.stdenv.hostPlatform.parsed.cpu.name;
in
runCommand "crychic-flatpak-${app.version}-${arch}"
  {
    nativeBuildInputs = [
      gnutar
      gzip
    ];
  }
  ''
    mkdir -p "$out/files"
    tar -xzf ${app.tarball}/crychic.tar.gz --strip-components=1 -C "$out/files"
    cat > "$out/metadata" <<'EOF'
    [Application]
    name=${app.appID}
    runtime=org.gnome.Platform/${arch}/51
    command=crychic

    [Context]
    shared=network;ipc;
    sockets=wayland;fallback-x11;pulseaudio;
    devices=dri;
    EOF
  ''
