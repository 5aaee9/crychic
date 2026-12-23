{
  lib,
  writeShellApplication,
  coreutils,
  flatpak,
  librsvg,
  gnupg,
  ostree,
  util-linux,
  gnugrep,
}:
writeShellApplication {
  name = "publish-flatpak";
  meta.platforms = lib.platforms.linux;
  runtimeEnv.GDK_PIXBUF_MODULE_FILE = "${librsvg}/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache";
  runtimeInputs = [
    coreutils
    flatpak
    gnupg
    ostree
    util-linux
    gnugrep
  ];
  text = builtins.readFile ../../../scripts/release/publish-flatpak;
}
