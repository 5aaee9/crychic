{
  lib,
  stdenvNoCC,
  buildPackages,
  crychic-unwrapped,
  crychic-ffmpeg,
  crychic-tinyasr,
  patchelf,
  nukeReferences,
  android-runtime,
  pname ? "crychic-apk",
  appID ? "moe.crychic.app",
}:

let
  nsgo = crychic-unwrapped.nsgo.override { androidRuntime = android-runtime; };
  ndk = "${crychic-ffmpeg.stdenv.cc.cc}/toolchain";
  # Android supplies zlib. The APK carries the other codec libraries.
  codecs = lib.filter (dep: dep.pname != "zlib") crychic-ffmpeg.libraries;
  installLicenses = buildPackages.callPackage ../../pkgs/crychic-ffmpeg/licenses.nix { };
  nativeLicenses = buildPackages.runCommand "crychic-android-licenses" { } ''
    cd ${buildPackages.srcOnly crychic-ffmpeg}
    ${installLicenses crychic-ffmpeg codecs}
    install -Dm644 ${crychic-tinyasr.src}/LICENSE $out/share/licenses/crychic-tinyasr/LICENSE
    install -Dm644 ${ndk}/NOTICE $out/share/licenses/libc++/NOTICE
  '';
in
# Unsigned: the signing key never enters a derivation.
stdenvNoCC.mkDerivation (finalAttrs: {
  inherit pname;
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [
    nsgo
    buildPackages.llvmPackages.llvm
    patchelf
    nukeReferences
  ];

  allowedReferences = [ ];

  buildCommand = ''
    mkdir -p payload "$out"
    ln -s ${lib.getExe finalAttrs.passthru.unwrapped} payload/crychic
    (
      cat ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt
      cd ${nativeLicenses}/share/licenses
      for file in */* */*/*; do
        [[ -f $file ]] || continue
        printf '\n%s\n\n' "$file"
        cat "$file"
      done
    ) > payload/THIRD_PARTY_NOTICES.txt

    # FFmpeg and the libraries it links, which an APK holds as lib*.so in one
    # directory: versioned names lose their version, zlib is the system's.
    search=(${
      lib.escapeShellArgs (
        map (p: "${p}/lib") (
          [
            (lib.getLib crychic-ffmpeg)
            (lib.getLib crychic-tinyasr)
          ]
          ++ codecs
        )
        # OpenH264 links the NDK's C++ runtime, which an app carries itself.
        ++ [
          "${ndk}/sysroot/usr/lib/${stdenvNoCC.hostPlatform.parsed.cpu.name}-linux-android"
        ]
      )
    })
    system=" libc.so libm.so libdl.so liblog.so libandroid.so libmediandk.so libz.so "
    queue=(libavutil.so libswresample.so libswscale.so libavcodec.so libavformat.so libavfilter.so libtinyasr.so)
    declare -A seen
    while ((''${#queue[@]})); do
      name=''${queue[0]}
      queue=("''${queue[@]:1}")
      lib=payload/''${name%%.so*}.so
      [[ -n ''${seen[$lib]:-} ]] && continue
      seen[$lib]=1
      file=
      for dir in "''${search[@]}"; do
        if [[ -e $dir/$name ]]; then file=$(readlink -f "$dir/$name"); break; fi
      done
      [[ -n $file ]] || { echo "missing $name" >&2; exit 1; }
      install -m644 "$file" "$lib"
      llvm-strip --strip-unneeded "$lib"
      # The app's process is an executable of its own, whose linker looks for a
      # library's dependencies in the system's directories, not beside it.
      patchelf --set-rpath '$ORIGIN' --set-soname "$(basename "$lib")" "$lib"
      for needed in $(patchelf --print-needed "$lib"); do
        base=''${needed%%.so*}.so
        [[ $needed == "$base" ]] || patchelf --replace-needed "$needed" "$base" "$lib"
        [[ $system == *" $base "* ]] || queue+=("$needed")
      done
      nuke-refs "$lib"
    done

    export HOME="$TMPDIR"
    nsgo package \
      -target android_arm64 \
      -id ${finalAttrs.passthru.appID} \
      -from payload \
      -exe crychic \
      -version ${finalAttrs.version} \
      -build-number ${toString finalAttrs.passthru.unwrapped.versionInfo.versionCode} \
      -o "$out/crychic.apk" \
      ${finalAttrs.passthru.unwrapped.nsgoConfig}/cmd/crychic
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    inherit appID;
    # SHA-256 of the certificate every release is signed with.
    certificate = "1cac13071b543bc49337f9bef33c997544811b71e34f4664431d477ca4c0bb44";
  };
})
