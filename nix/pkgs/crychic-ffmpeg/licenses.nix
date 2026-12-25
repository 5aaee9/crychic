{ lib, srcOnly }:

# The shell lines that install, beside FFmpeg's own, the licenses of the
# libraries a package's copy of crychic-ffmpeg links in statically.
libraries:
let
  files = {
    libopus = [ "COPYING" ];
    dav1d = [ "COPYING" ];
    libvpx = [
      "LICENSE"
      "PATENTS"
    ];
    openh264 = [ "LICENSE" ];
    zlib = [ "LICENSE" ];
  };
in
''
  licenses=$out/share/licenses/crychic-ffmpeg
  install -Dm644 COPYING.LGPLv2.1 $licenses/COPYING.LGPLv2.1
''
+ lib.concatMapStrings (dep: ''
  install -Dm644 -t $licenses/${dep.pname} ${
    lib.concatMapStringsSep " " (f: "${srcOnly dep}/${f}") files.${dep.pname}
  }
'') libraries
