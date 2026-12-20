{
  stdenvNoCC,
  formats,
  appstream,
  unwrapped,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "crychic-flatpak-${unwrapped.version}-${finalAttrs.passthru.arch}";
  nativeBuildInputs = [ appstream ];
  passthru = {
    appID = unwrapped.metainfoID;
    arch = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
    metadata = (formats.ini { }).generate "metadata" {
      Application = {
        name = finalAttrs.passthru.appID;
        runtime = "org.gnome.Platform/${finalAttrs.passthru.arch}/51";
        command = "crychic";
      };
      Context = {
        shared = "network;ipc;";
        sockets = "wayland;fallback-x11;pulseaudio;";
        devices = "dri;";
        filesystems = "xdg-run/pipewire-0;";
      };
    };
  };
  buildCommand = ''
    root="$out/files"
    ${(unwrapped.linuxFiles finalAttrs.passthru.appID).install}
    info="$root/share/app-info"
    appstreamcli compose --prefix=/ --origin=${finalAttrs.passthru.appID} --image-format=png       --data-dir="$info/xmls" --icons-dir="$info/icons" "$root"
    test -s "$info/xmls/${finalAttrs.passthru.appID}.xml.gz"
    install -m644 ${finalAttrs.passthru.metadata} "$out/metadata"
  '';
})
