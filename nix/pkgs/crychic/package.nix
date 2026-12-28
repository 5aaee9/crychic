{
  lib,
  stdenvNoCC,
  runtimeShell,
  crychic-unwrapped,
  crychic-app,
  makeWrapper,
  copyDesktopItems,
  gtk4,
  libadwaita,
  graphene,
  glib,
  gdk-pixbuf,
  pango,
  cairo,
  fontconfig,
  freetype,
  libepoxy,
  libopus,
  libva,
  libGL,
  libxkbcommon,
  wayland,
  libx11,
  libxcursor,
  libxi,
  libxrandr,
  libnotify,
  libpulseaudio,
  libsoup_3,
  glib-networking,
  pipewire,
  alsa-lib,
  icu,
  gst_all_1,
  libglycin,
  glycin-loaders,
  crychic-ffmpeg,
  crychic-tinyasr,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic";
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  src = lib.fileset.toSource {
    root = ../../..;
    fileset = ../../../assets/logo/linux;
  };

  nativeBuildInputs = lib.optionals stdenvNoCC.hostPlatform.isLinux [
    copyDesktopItems
    makeWrapper
  ];

  desktopItems = lib.optionals stdenvNoCC.hostPlatform.isLinux [
    finalAttrs.passthru.unwrapped.desktopItem
  ];

  dontUnpack = stdenvNoCC.hostPlatform.isDarwin;
  dontConfigure = true;
  dontBuild = true;

  installPhase = ''
    runHook preInstall
    install -Dm644 ${../../../LICENSE} $out/share/licenses/crychic/LICENSE
    install -Dm644 ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
      $out/share/licenses/crychic/THIRD_PARTY_NOTICES.txt
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isLinux ''
    install -Dm644 -t $out/share/metainfo \
      ${finalAttrs.passthru.unwrapped.metainfo}/share/metainfo/*.metainfo.xml
    install -Dm644 assets/logo/linux/hicolor/scalable/apps/crychic.svg \
      $out/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg
    install -Dm644 assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg \
      $out/share/icons/hicolor/symbolic/apps/${finalAttrs.passthru.unwrapped.appID}-symbolic.svg
    # Only gtk4paintablesink and AV1 decoding (gst-plugins-bad no longer ships
    # dav1d) from gst-plugins-rs, so the closure skips its other plug-ins.
    install -Dm755 -t $out/lib/gstreamer-1.0 \
      ${gst_all_1.gst-plugins-rs}/lib/gstreamer-1.0/libgst{dav1d,gtk4}.so
    makeWrapper ${lib.getExe finalAttrs.passthru.unwrapped} $out/bin/crychic \
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}" \
      --prefix XDG_DATA_DIRS : "${finalAttrs.passthru.gsettingsPath}" \
      --prefix XDG_DATA_DIRS : "${finalAttrs.passthru.glycinDataPath}" \
      --prefix GIO_EXTRA_MODULES : "${finalAttrs.passthru.gioModulesPath}" \
      --prefix GST_PLUGIN_SYSTEM_PATH_1_0 : "$out/lib/gstreamer-1.0:${
        lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" (
          lib.remove gst_all_1.gst-plugins-rs finalAttrs.passthru.gstPlugins
        )
      }"
  ''
  + lib.optionalString stdenvNoCC.hostPlatform.isDarwin ''
    mkdir -p $out/Applications $out/bin
    cp -a ${crychic-app}/Applications/Crychic.app $out/Applications/Crychic.app

    substitute ${./open.sh} "$out/bin/crychic" --subst-var-by shell "${runtimeShell}" --subst-var out
    chmod +x "$out/bin/crychic"
  ''
  + ''
    runHook postInstall
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    ffmpeg = crychic-ffmpeg;
    tinyasr = crychic-tinyasr;
    # Loaded with dlopen at runtime because the build has CGO disabled.
    runtimeLibs = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      libopus
      libva
      gtk4
      libadwaita
      graphene
      glib
      gdk-pixbuf
      pango
      cairo
      fontconfig
      freetype
      libepoxy
      libGL
      libxkbcommon
      wayland
      libx11
      libxcursor
      libxi
      libxrandr
      libnotify
      libpulseaudio
      pipewire
      libsoup_3
      alsa-lib
      icu
      # Video playback: GStreamer core, its app and video libraries, and
      # GstPlay from the bad plug-ins.
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
      gst_all_1.gst-plugins-bad
      # Image decoding outside Go's heap, in sandboxed loaders.
      libglycin
      # Media playback, codecs and media files (nsgo-media).
      crychic-ffmpeg
      # On-device voice message transcription (TinyASR).
      crychic-tinyasr
    ];
    # GTK's own file chooser, used without a portal, aborts without its schema.
    gsettingsPath = lib.optionalString stdenvNoCC.hostPlatform.isLinux (glib.getSchemaDataDirPath gtk4);
    # Glycin finds its loaders through XDG_DATA_DIRS.
    glycinDataPath = lib.optionalString stdenvNoCC.hostPlatform.isLinux "${glycin-loaders}/share";
    # GStreamer plug-ins that decode media and output audio. Setting the
    # plug-in path replaces GStreamer's default, so it lists GStreamer's own
    # core elements (filesrc, typefind) too.
    # libsoup gets TLS from GIO's glib-networking module.
    gioModulesPath = lib.optionalString stdenvNoCC.hostPlatform.isLinux "${glib-networking}/lib/gio/modules";
    gstPlugins = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
      gst_all_1.gst-plugins-good
      gst_all_1.gst-plugins-bad
      # The AppImage reads this list from the native package set of another
      # system, so every entry must come from the binary cache.
      gst_all_1.gst-plugins-rs
      pipewire
    ];
  };

  meta = {
    inherit (finalAttrs.passthru.unwrapped.meta) description license;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
})
