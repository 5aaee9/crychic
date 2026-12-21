{
  lib,
  crychic,
  nukeReferences,
  pax-utils,
  patchelf,
  appimage-type2-runtime,
  stdenvNoCC,
  squashfsTools,
  unwrapped,
  xkeyboard-config,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "${finalAttrs.passthru.unwrapped.releasePrefix}.AppImage";
  nativeBuildInputs = [
    squashfsTools
    pax-utils
    patchelf
    nukeReferences
  ];
  allowedReferences = [ ];

  passthru = {
    inherit unwrapped;
    # Playback only decodes, so gst-libav gets an FFmpeg without external
    # encoders, filters, protocols and the libraries they pull in.
    gstPlugins = map (
      plugin:
      if lib.getName plugin == "gst-libav" then
        plugin.override (old: {
          ffmpeg-headless = old.ffmpeg-headless.override {
            withAom = false;
            withAmf = false;
            withAss = false;
            withBluray = false;
            withDvdnav = false;
            withDvdread = false;
            withFontconfig = false;
            withFreetype = false;
            withFribidi = false;
            withGmp = false;
            withGnutls = false;
            withHarfbuzz = false;
            withMp3lame = false;
            withNetwork = false;
            withOpenapv = false;
            withOpencl = false;
            withOpenjpeg = false;
            withOpenmpt = false;
            withRist = false;
            withRubberband = false;
            withSoxr = false;
            withSpeex = false;
            withSrt = false;
            withSsh = false;
            withSvtav1 = false;
            withTheora = false;
            withVidStab = false;
            withWebp = false;
            withX264 = false;
            withX265 = false;
            withXml2 = false;
            withXvid = false;
            withZimg = false;
            withZvbi = false;
          };
        })
      else
        plugin
    ) crychic.gstPlugins;
    runtime = appimage-type2-runtime.override {
      arch = finalAttrs.passthru.unwrapped.stdenv.hostPlatform.parsed.cpu.name;
    };
  };

  buildCommand = ''
    root=AppDir/usr
    ${(finalAttrs.passthru.unwrapped.linuxFiles finalAttrs.passthru.unwrapped.appID).install}
    libdir=$root/lib
    plugins=$libdir/gstreamer-1.0
    gio=$libdir/gio/modules
    mkdir -p "$plugins" "$gio"
    install -m755 ${crychic.gioModulesPath}/libgiognutls.so "$gio/"
    cp -rL ${xkeyboard-config}/share/X11 "$root/share/"
    cp -rL ${crychic.gsettingsPath}/glib-2.0 "$root/share/"
    # Keep the playback pipeline, not the encoders and capture plug-ins.
    for dir in ${
      lib.escapeShellArgs (map (p: "${lib.getLib p}/lib/gstreamer-1.0") finalAttrs.passthru.gstPlugins)
    }; do
      for name in coreelements typefindfunctions playback app autodetect libav \
        audioconvert audiofx audiomixer audioparsers audioresample pulseaudio soup volume \
        pipewire video4linux2 videofilter videoconvertscale videorate videoparsersbad \
        codecalpha webrtcdsp subparse pbtypes rawparse dav1d \
        isomp4 matroska ogg opus vorbis vpx wavparse id3demux; do
        plugin="$dir/libgst$name.so"
        if [[ -f $plugin ]]; then install -m755 "$plugin" "$plugins/"; fi
      done
    done
    for name in coreelements playback isomp4 libav pipewire video4linux2 \
      audiofx videofilter soup codecalpha webrtcdsp dav1d; do
      test -f "$plugins/libgst$name.so"
    done

    libs=()
    for dir in ${lib.escapeShellArgs (map (p: "${lib.getLib p}/lib") crychic.runtimeLibs)}; do
      for so in "$dir"/*.so.*[0-9]; do
        case "$so" in
          # Glycin must match the host's sandbox helper and loader configuration.
          */libglycin-*.so.*) continue ;;
          # Avoid copying extra libva libs from runtimeLibs; lddtree still pulls libva.so.2 and libva-drm.so.2 for gst-libav.
          */libva*.so.*) continue ;;
          # nsgo dlopens libicuuc only.
          */libicu*.so.*) [[ $so == */libicuuc.so.* ]] || continue ;;
          */libgstapp-*|*/libgstreamer-*|*/libgstvideo-*|*/libgstplay-*) ;;
          */libgst*.so.*) continue ;;
        esac
        [[ -f $so && ! -L $so ]] && libs+=("$so")
      done
    done
    set -o pipefail
    lddtree -l "''${libs[@]}" "$plugins"/*.so "$gio"/*.so | sort -u > deps
    while read -r so; do
      [[ $so == /* ]] || continue
      name=$(patchelf --print-soname "$so")
      [[ -n $name ]] || continue
      install -Dm755 "$so" "$libdir/$name"
    done < deps
    libc=$(dirname "$(grep -m1 '/libc.so.6$' deps)")
    install -m755 "$libc"/{ld-linux-*.so.*,libdl.so.2,libpthread.so.0} "$libdir/"
    for so in "$libdir"/*.so* "$plugins"/*.so "$gio"/*.so; do
      fixes=()
      while read -r dep; do
        case "$dep" in
          /*)
            name=$(basename "$dep")
            install -m755 "$dep" "$libdir/$name"
            fixes+=(--replace-needed "$dep" "$name")
            ;;
          libvulkan.so) fixes+=(--replace-needed "$dep" libvulkan.so.1) ;;
        esac
      done < <(patchelf --print-needed "$so")
      if (( ''${#fixes[@]} )); then patchelf "''${fixes[@]}" "$so"; fi
      patchelf --remove-rpath "$so"
    done
    patchelf --print-needed "$root/bin/crychic" "$libdir"/*.so* "$plugins"/*.so "$gio"/*.so | sort -u > needed
    while read -r name; do
      [[ -f $libdir/$name ]] || { echo "Missing dependency: $name" >&2; exit 1; }
    done < needed
    # nixpkgs hardcodes the store path to libsoup for g_module_open, which nuke-refs breaks.
    soup_soname=libsoup-3.0.so.0
    soup_path=$(grep -aoEm1 "/nix/store/[0-9a-z]{32}-libsoup-[^/]+/lib/$soup_soname" "$plugins/libgstsoup.so")
    soup_pad=$(printf '\\x00%.0s' $(seq 1 $(( ''${#soup_path} - ''${#soup_soname} ))))
    LC_ALL=C sed -i "s|$soup_path|$soup_soname$soup_pad|g" "$plugins/libgstsoup.so"
    nuke-refs "$libdir"/*.so* "$plugins"/*.so "$gio"/*.so
    install -m755 ${./appimage-run.sh} AppDir/AppRun
    ln -s usr/share/applications/${finalAttrs.passthru.unwrapped.appID}.desktop AppDir/${finalAttrs.passthru.unwrapped.appID}.desktop
    ln -s usr/share/icons/hicolor/scalable/apps/${finalAttrs.passthru.unwrapped.appID}.svg AppDir/${finalAttrs.passthru.unwrapped.appID}.svg
    ln -s ${finalAttrs.passthru.unwrapped.appID}.svg AppDir/.DirIcon

    # nsgo verifies gzip SquashFS and looks up the release by the running app ID.
    meta="$root/share/metainfo/${finalAttrs.passthru.unwrapped.appID}.metainfo.xml"
    mv "$root/share/metainfo/${finalAttrs.passthru.unwrapped.metainfoID}.metainfo.xml" "$meta"
    substituteInPlace "$meta" \
      --replace-fail '<id>${finalAttrs.passthru.unwrapped.metainfoID}</id>' '<id>${finalAttrs.passthru.unwrapped.appID}</id>' \
      --replace-fail '</component>' '<releases><release version="${finalAttrs.passthru.unwrapped.version}" date="${finalAttrs.passthru.unwrapped.versionInfo.releaseDate}"/></releases></component>'
    mksquashfs AppDir app.squashfs -noappend -all-root -comp gzip -no-progress
    mkdir "$out"
    cat ${lib.getExe finalAttrs.passthru.runtime} app.squashfs > "$out/crychic.AppImage"
    chmod +x "$out/crychic.AppImage"
  '';
})
