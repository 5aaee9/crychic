{ lib, srcOnly }:

# The shell lines that install the licenses a package's copy of crychic-ffmpeg
# carries: FFmpeg's, a notice of how this build was made from which sources,
# with its patches, as the LGPL asks, and the licenses of the libraries it
# links in statically.
ffmpeg: libraries:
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
  inherit (ffmpeg) src;
  # Flags that name paths, such as --prefix or --incdir, whose output
  # placeholders the build would turn into references, say nothing of the build
  # outside this machine.
  flags = lib.filter (
    flag: !lib.hasInfix builtins.storeDir flag && !lib.hasInfix "=/" flag
  ) ffmpeg.configureFlags;
  notice = ''
    FFmpeg ${ffmpeg.version}, built by Crychic's Nix packaging (nix/pkgs/crychic-ffmpeg, from nixpkgs' ffmpeg) under the LGPL 2.1 or later.

    Source: ${src.url or (lib.head src.urls)}${lib.optionalString (src ? rev) " at ${src.rev}"}
    Hash of the source tree (Nix, SHA-256): ${src.outputHash}

    Changed by these patches, which NOTICE-ffmpeg.patch holds:
    ${lib.concatMapStrings (patch: "  ${patch.name or (baseNameOf patch)}\n") ffmpeg.patches}
    Configured with:
    ${lib.concatMapStrings (flag: "  ${flag}\n") flags}'';
in
''
  licenses=$out/share/licenses/crychic-ffmpeg
  install -Dm644 COPYING.LGPLv2.1 $licenses/COPYING.LGPLv2.1
  cat > $licenses/NOTICE-BUILD.txt <<'NOTICE'
  ${builtins.unsafeDiscardStringContext notice}NOTICE
''
# As nsgo-media's notices hold its changes, in a file named as a notice.
+ lib.optionalString (ffmpeg.patches != [ ]) ''
  cat ${lib.escapeShellArgs ffmpeg.patches} > $licenses/NOTICE-ffmpeg.patch
''
+ lib.concatMapStrings (dep: ''
  install -Dm644 -t $licenses/${dep.pname} ${
    lib.concatMapStringsSep " " (f: "${srcOnly dep}/${f}") files.${dep.pname}
  }
'') libraries
