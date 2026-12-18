{
  lib,
  crychic,
  nukeReferences,
  pax-utils,
  patchelf,
  fetchurl,
  runCommand,
  squashfsTools,
  unwrapped,
  xkeyboard-config,
}:
let
  inherit (unwrapped) appID;
  arch = unwrapped.stdenv.hostPlatform.parsed.cpu.name;
  runtime = fetchurl {
    url = "https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-${arch}";
    hash =
      {
        x86_64 = "sha256-L8qLRDySUQ8Ug6iD9gBhrQm0a5eLJjHIB82HOkfsJg0=";
        aarch64 = "sha256-AMvfz5F8xsD/bTNH1Z4Moff0Wm3xpCig1tinhmTYdEQ=";
      }
      .${arch};
  };
in
runCommand "${unwrapped.releasePrefix}.AppImage"
  {
    nativeBuildInputs = [
      squashfsTools
      pax-utils
      patchelf
      nukeReferences
    ];
    allowedReferences = [ ];
  }
  ''
    root=AppDir/usr
    ${(unwrapped.linuxFiles appID).install}
    libdir=$root/lib
    plugins=$libdir/gstreamer-1.0
    mkdir -p "$plugins"
    cp -rL ${xkeyboard-config}/share/X11 "$root/share/"
    cp -rL ${crychic.gsettingsPath}/glib-2.0 "$root/share/"
    # Keep the playback pipeline, not the encoders and capture plug-ins.
    for dir in ${
      lib.escapeShellArgs (map (p: "${lib.getLib p}/lib/gstreamer-1.0") crychic.gstPlugins)
    }; do
      for name in coreelements typefindfunctions playback app autodetect libav \
        audioconvert audiomixer audioparsers audioresample pulseaudio volume \
        videoconvertscale videorate videoparsersbad subparse pbtypes rawparse \
        isomp4 matroska ogg opus vorbis vpx wavparse id3demux; do
        plugin="$dir/libgst$name.so"
        if [[ -f $plugin ]]; then install -m755 "$plugin" "$plugins/"; fi
      done
    done
    for name in coreelements playback isomp4 libav; do
      test -f "$plugins/libgst$name.so"
    done

    libs=()
    for dir in ${lib.escapeShellArgs (map (p: "${lib.getLib p}/lib") crychic.runtimeLibs)}; do
      for so in "$dir"/*.so.*[0-9]; do
        case "$so" in
          # Glycin must match the host's sandbox helper and loader configuration.
          */libglycin-*.so.*) continue ;;
          */libgstapp-*|*/libgstreamer-*|*/libgstvideo-*|*/libgstplay-*) ;;
          */libgst*.so.*) continue ;;
        esac
        [[ -f $so && ! -L $so ]] && libs+=("$so")
      done
    done
    set -o pipefail
    lddtree -l "''${libs[@]}" "$plugins"/*.so | sort -u > deps
    while read -r so; do
      [[ $so == /* ]] || continue
      name=$(patchelf --print-soname "$so")
      [[ -n $name ]] || continue
      install -Dm755 "$so" "$libdir/$name"
    done < deps
    libc=$(dirname "$(grep -m1 '/libc.so.6$' deps)")
    install -m755 "$libc"/{ld-linux-*.so.*,libdl.so.2,libpthread.so.0} "$libdir/"
    for so in "$libdir"/*.so* "$plugins"/*.so; do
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
    patchelf --print-needed "$root/bin/crychic" "$libdir"/*.so* "$plugins"/*.so | sort -u > needed
    while read -r name; do
      [[ -f $libdir/$name ]] || { echo "Missing dependency: $name" >&2; exit 1; }
    done < needed
    nuke-refs "$libdir"/*.so* "$plugins"/*.so
    install -m755 ${./appimage-run.sh} AppDir/AppRun
    ln -s usr/share/applications/${appID}.desktop AppDir/${appID}.desktop
    ln -s usr/share/icons/hicolor/scalable/apps/${appID}.svg AppDir/${appID}.svg
    ln -s ${appID}.svg AppDir/.DirIcon

    # nsgo verifies gzip SquashFS and looks up the release by the running app ID.
    meta="$root/share/metainfo/${appID}.metainfo.xml"
    mv "$root/share/metainfo/${unwrapped.metainfoID}.metainfo.xml" "$meta"
    substituteInPlace "$meta" \
      --replace-fail '<id>${unwrapped.metainfoID}</id>' '<id>${appID}</id>' \
      --replace-fail '</component>' '<releases><release version="${unwrapped.version}"/></releases></component>'
    mksquashfs AppDir app.squashfs -noappend -all-root -comp gzip -no-progress
    mkdir "$out"
    cat ${runtime} app.squashfs > "$out/crychic.AppImage"
    chmod +x "$out/crychic.AppImage"
  ''
