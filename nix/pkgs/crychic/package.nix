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
    makeWrapper ${lib.getExe finalAttrs.passthru.unwrapped} $out/bin/crychic \
      --prefix LD_LIBRARY_PATH : "${lib.makeLibraryPath finalAttrs.passthru.runtimeLibs}" \
      --prefix XDG_DATA_DIRS : "${finalAttrs.passthru.gsettingsPath}" \
      --prefix XDG_DATA_DIRS : "${finalAttrs.passthru.glycinDataPath}" \
      --prefix GST_PLUGIN_SYSTEM_PATH_1_0 : "${
        lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" finalAttrs.passthru.gstPlugins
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
      alsa-lib
      icu
      # Voice 3A, camera, and screen capture: GStreamer core, app, and video.
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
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
    # GStreamer plug-ins for voice 3A (webrtcdsp), camera, and screen capture.
    # Setting the plug-in path replaces GStreamer's default, so it lists
    # GStreamer's own core elements too.
    gstPlugins = lib.optionals stdenvNoCC.hostPlatform.isLinux [
      gst_all_1.gstreamer
      gst_all_1.gst-plugins-base
      gst_all_1.gst-plugins-good
      gst_all_1.gst-plugins-bad
      pipewire
    ];
  };

  meta = {
    inherit (finalAttrs.passthru.unwrapped.meta) description license;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
})
