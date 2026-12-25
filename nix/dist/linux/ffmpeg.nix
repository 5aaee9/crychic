{ lib, crychic-ffmpeg-portable }:

# The shell lines that put the portable FFmpeg into a Linux package.
rec {
  # Its libraries into dir, beside crychic, where nsgo-media looks first, and
  # their licenses into licenses.
  install =
    { dir, licenses }:
    ''
      for so in ${lib.getLib crychic-ffmpeg-portable}/lib/lib*.so.*; do
        # nsgo-media opens each library by its soname, a link to the file.
        if [[ -L $so && $so =~ \.so\.[0-9]+$ ]]; then
          install -Dm755 "$(readlink -f "$so")" "${dir}/$(basename "$so")"
        fi
      done
      mkdir -p "$(dirname "${licenses}")"
      cp -r --no-preserve=mode ${crychic-ffmpeg-portable.out}/share/licenses/crychic-ffmpeg "${licenses}"
    '';

  # Into the files linuxFiles installed under root: crychic moves into
  # lib/crychic beside the libraries, and bin links to it.
  installBesideLinuxFiles =
    root:
    ''
      install -d "${root}/lib/crychic"
      mv "${root}/bin/crychic" "${root}/lib/crychic/crychic"
      ln -s ../lib/crychic/crychic "${root}/bin/crychic"
    ''
    + install {
      dir = "${root}/lib/crychic";
      licenses = "${root}/share/licenses/crychic-ffmpeg";
    };
}
