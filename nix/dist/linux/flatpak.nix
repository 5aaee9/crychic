{
  stdenvNoCC,
  formats,
  appstream,
  crychic-unwrapped,
  crychic-ffmpeg-portable,
  portableFFmpeg,
  crychic-tinyasr-portable,
  portableTinyASR,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "crychic-flatpak-${crychic-unwrapped.version}-${finalAttrs.passthru.arch}";
  nativeBuildInputs = [ appstream ];
  allowedReferences = [ ];
  passthru = {
    appID = crychic-unwrapped.metainfoID;
    ffmpeg = crychic-ffmpeg-portable;
    tinyasr = crychic-tinyasr-portable;
    arch = stdenvNoCC.hostPlatform.parsed.cpu.name;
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
    ${(crychic-unwrapped.linuxFiles finalAttrs.passthru.appID).install}
    ${portableFFmpeg.installBesideLinuxFiles "$root"}
    ${portableTinyASR.install {
      dir = "$root/lib/crychic";
      licenses = "$root/share/licenses/crychic-tinyasr";
    }}
    info="$root/share/app-info"
    appstreamcli compose --prefix=/ --origin=${finalAttrs.passthru.appID} --image-format=png       --data-dir="$info/xmls" --icons-dir="$info/icons" "$root"
    test -s "$info/xmls/${finalAttrs.passthru.appID}.xml.gz"
    install -m644 ${finalAttrs.passthru.metadata} "$out/metadata"
  '';
})
