#!/bin/sh
set -eu
root="$APPDIR/usr"
export XDG_DATA_DIRS="$root/share:${XDG_DATA_DIRS:-/usr/local/share:/usr/share}"
export GST_PLUGIN_SYSTEM_PATH_1_0="$root/lib/gstreamer-1.0"
export GST_REGISTRY_FORK=no
export GIO_MODULE_DIR="$root/lib/gio/modules"
export XKB_CONFIG_ROOT="$root/share/X11/xkb"
if [ -z "${FONTCONFIG_FILE:-}" ] && [ -f /etc/fonts/fonts.conf ]; then
  export FONTCONFIG_FILE=/etc/fonts/fonts.conf
fi
arch=$(uname -m)
# Bundled libva-minimal does not include Fedora/openSUSE's /usr/lib64/dri.
if [ -z "${LIBVA_DRIVERS_PATH:-}" ] && [ -d /usr/lib64/dri ]; then
  LIBVA_DRIVERS_PATH="/usr/lib64/dri:/run/opengl-driver/lib/dri:/usr/lib/$arch-linux-gnu/dri:/usr/lib/dri"
  export LIBVA_DRIVERS_PATH
fi

# Keep the bundled libc out of programs Crychic launches.
libs="$root/lib:/usr/lib/$arch-linux-gnu:/usr/lib64:/usr/lib:/run/opengl-driver/lib"
exec "$root"/lib/ld-linux-*.so.* --library-path "$libs" "$root/bin/crychic" "$@"
