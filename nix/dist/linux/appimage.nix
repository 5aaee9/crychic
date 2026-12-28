{
  lib,
  buildPackages,
  crychic,
  nukeReferences,
  pax-utils,
  patchelf,
  appimage-type2-runtime,
  stdenvNoCC,
  squashfsTools,
  crychic-unwrapped,
  crychic-ffmpeg-portable,
  portableFFmpeg,
  crychic-tinyasr-portable,
  portableTinyASR,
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
    unwrapped = crychic-unwrapped;
    runtime = appimage-type2-runtime;
    ffmpeg = crychic-ffmpeg-portable;
    tinyasr = crychic-tinyasr-portable;
  };

  buildCommand = ''
    root=AppDir/usr
    ${(finalAttrs.passthru.unwrapped.linuxFiles finalAttrs.passthru.unwrapped.appID).install}
    libdir=$root/lib
    plugins=$libdir/gstreamer-1.0
    gio=$libdir/gio/modules
    mkdir -p "$plugins" "$gio"
    # AppRun starts crychic through the bundled ld.so, which the kernel then
    # reports as the executable, so nsgo-media looks for FFmpeg beside it.
    ${portableFFmpeg.install {
      dir = "$libdir";
      licenses = "$root/share/licenses/crychic-ffmpeg";
    }}
    ${portableTinyASR.install {
      dir = "$libdir";
      licenses = "$root/share/licenses/crychic-tinyasr";
    }}
    install -m755 ${crychic.gioModulesPath}/libgiognutls.so "$gio/"
    cp -rL ${buildPackages.xkeyboard-config}/share/X11 "$root/share/"
    cp -rL ${crychic.gsettingsPath}/glib-2.0 "$root/share/"
    # Keep the playback pipeline, not the encoders and capture plug-ins.
    for dir in ${
      lib.escapeShellArgs (map (p: "${lib.getLib p}/lib/gstreamer-1.0") crychic.gstPlugins)
    }; do
      for name in coreelements typefindfunctions playback app autodetect \
        audioconvert audiofx audiomixer audioparsers audioresample pulseaudio soup volume \
        pipewire video4linux2 videofilter videoconvertscale videorate videoparsersbad \
        codecalpha webrtcdsp subparse pbtypes rawparse dav1d \
        isomp4 matroska ogg opus vorbis vpx wavparse id3demux; do
        plugin="$dir/libgst$name.so"
        if [[ -f $plugin ]]; then install -m755 "$plugin" "$plugins/"; fi
      done
    done
    for name in coreelements playback isomp4 pipewire video4linux2 \
      audiofx videofilter soup codecalpha webrtcdsp dav1d; do
      test -f "$plugins/libgst$name.so"
    done

    libs=()
    # The portable FFmpeg above replaces the system's crychic-ffmpeg.
    for dir in ${
      lib.escapeShellArgs (
        map (p: "${lib.getLib p}/lib") (
          lib.subtractLists [ crychic.ffmpeg crychic.tinyasr ] crychic.runtimeLibs
        )
      )
    }; do
      for so in "$dir"/*.so.*[0-9]; do
        case "$so" in
          # Glycin must match the host's sandbox helper and loader configuration.
          */libglycin-*.so.*) continue ;;
          # The portable FFmpeg needs libva and its DRM display only.
          */libva*.so.*) [[ $so == */libva.so.* || $so == */libva-drm.so.* ]] || continue ;;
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
      # nixpkgs' FFmpeg would bring GPL codecs and network protocols.
      if [[ -e ${lib.getLib crychic-ffmpeg-portable}/lib/$name ]]; then
        echo "$so would replace the portable $name" >&2
        exit 1
      fi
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
