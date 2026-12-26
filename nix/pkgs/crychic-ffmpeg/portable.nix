{
  callPackage,
  pkgsZig,
  buildPackages,
  libva-minimal,
  libdrm,
}:

# crychic-ffmpeg for the deb, rpm, pacman and tarball packages, which carry
# it because most distributions ship no FFmpeg 9. nixpkgs links against its
# own glibc, newer than any distribution's, so Zig, which links against
# stubs of an older one, builds it; postFixup fails the build if a library
# needs a glibc newer than glibcFloor. libva and libdrm stay the system's;
# FFmpeg calls vaMapBuffer2, so the packages require libva 2.21.
let
  llvm = buildPackages.llvmPackages.llvm;
  # RHEL 9's, older than any distribution with the packages' GTK 4.14 and
  # libva 2.21.
  glibcFloor = "2.34";
in
(callPackage ./bundled.nix {
  pkgs = pkgsZig;
  # Zig's linker bypasses the ld-wrapper that adds gtest's rpath, so OpenH264's
  # tests cannot start.
  openh264Attrs = _: { doCheck = false; };
  ffmpegArgs = {
    libva = libva-minimal;
    inherit libva-minimal libdrm;
  };
}).overrideAttrs
  (old: {
    nativeBuildInputs = (old.nativeBuildInputs or [ ]) ++ [ llvm ];
    configureFlags = old.configureFlags ++ [
      # nixpkgs names a GCC the Zig toolchain has no wrapper for.
      "--cc=${pkgsZig.stdenv.cc.targetPrefix}cc"
      "--cxx=${pkgsZig.stdenv.cc.targetPrefix}c++"
      # Zig's binary tools have no nm or strip; llvm on PATH avoids baking its
      # store path into FFMPEG_CONFIGURATION.
      "--nm=llvm-nm"
      "--disable-stripping"
      # OpenH264 is C++, and Zig links libc++ in statically.
      "--extra-libs=-lc++"
      # nixpkgs' libva and libdrm need a newer glibc than Zig's stubs, which
      # fails configure's test programs; the libraries link the system's at
      # run time.
      "--extra-ldflags=-Wl,--allow-shlib-undefined"
    ];
    # Shipped packages do not carry $data, and FFmpeg embeds --datadir and
    # FFMPEG_DATADIR in config.h.
    postConfigure = (old.postConfigure or "") + ''

      remove-references-to -t "$data" config.h
    '';
    # Zig's glibc stubs have sysctl, whose header glibc 2.32 dropped.
    preBuild = (old.preBuild or "") + ''
      substituteInPlace config.h --replace-fail "#define HAVE_SYSCTL 1" "#define HAVE_SYSCTL 0"
    '';
    # The packages put the libraries in one directory, where each finds its
    # siblings. Zig's bintools lack strip, so strip here before scanning.
    postFixup = (old.postFixup or "") + ''
      for so in $lib/lib/lib*.so.*; do
        [[ -L $so ]] && continue
        llvm-strip --strip-unneeded "$so"
        patchelf --set-rpath '$ORIGIN' "$so"
        newest=$(llvm-objdump -T "$so" | grep -o 'GLIBC_2\.[0-9]*' | sort -uV | tail -n1)
        if [[ $(printf '%s\n' "$newest" GLIBC_${glibcFloor} | sort -V | tail -n1) != GLIBC_${glibcFloor} ]]; then
          echo "$so needs $newest, newer than glibc ${glibcFloor}" >&2
          exit 1
        fi
      done
    '';
    outputChecks = (old.outputChecks or { }) // {
      lib = (old.outputChecks.lib or { }) // {
        allowedReferences = [ ];
      };
    };
    meta = old.meta // {
      description = "FFmpeg 9 libraries for nsgo-media in Linux packages";
    };
  })
