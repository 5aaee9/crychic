{
  lib,
  stdenvNoCC,
  stdenvAdapters,
  callPackage,
  buildPackages,
  pkgsBuildBuild,
  libopus,
  dav1d,
  libvpx,
}:

# crychic-ffmpeg for a Mac or iOS app bundle. The app carries FFmpeg in its
# Frameworks, so its libraries must name each other by @rpath and link libvpx
# and dav1d in statically, where nixpkgs' builds link every library by store
# path. libopus is a library beside them, which nsgo-media also loads itself:
# FFmpeg's own Opus decoder conceals no lost packet and clicks after DTX.
# nixpkgs also has no Darwin toolchain on Linux, so clang, ld64.lld and Apple's
# SDK build nixpkgs' sources here, on Linux and on a Mac alike, with the flags
# nixpkgs gives them for this platform.
let
  inherit (stdenvNoCC) hostPlatform;
  llvm = buildPackages.llvmPackages;
  inherit (buildPackages) iphoneos-sdk;
  # iOS builds against Xcode's SDK, by the name clang reads its platform from.
  sdk =
    if hostPlatform.isiOS then
      "${iphoneos-sdk}/${iphoneos-sdk.sdkName}"
    else
      buildPackages.apple-sdk_15.src;
  sdkPaths =
    if hostPlatform.isiOS then
      [
        iphoneos-sdk
        iphoneos-sdk.sdk
      ]
    else
      [ sdk ];
  availabilityLib = "libclang_rt.${if hostPlatform.isiOS then "ios" else "osx"}.a";
  # clang reads the deployment target from the environment for darwin, and
  # from the triple for ios.
  clangTarget =
    if hostPlatform.isiOS then
      "${hostPlatform.config}${hostPlatform.darwinMinVersion}"
    else
      hostPlatform.config;

  # nixpkgs' wrappers expect ld64 on Darwin, so this stdenv runs clang and
  # ld64.lld unwrapped. clang finds the SDK and the deployment target in the
  # environment, so no build records the SDK's path.
  stdenv = stdenvAdapters.overrideMkDerivationArgs (prev: {
    nativeBuildInputs = [
      (lib.getBin llvm.clang-unwrapped)
      (lib.getBin llvm.lld)
      (lib.getBin llvm.llvm)
      buildPackages.pkg-config-unwrapped
      pkgsBuildBuild.removeReferencesTo
    ]
    ++ prev.nativeBuildInputs or [ ];
    env = {
      CC = "clang -target ${clangTarget}";
      CXX = "clang++ -target ${clangTarget}";
      AR = "llvm-ar";
      NM = "llvm-nm";
      RANLIB = "llvm-ranlib";
      STRIP = "llvm-strip";
      # Apart from CC, which also compiles: clang warns at a linker flag there,
      # and Meson's checks fail on warnings.
      LDFLAGS = "-fuse-ld=lld";
      SDKROOT = sdk;
      ${hostPlatform.darwinMinVersionVariable} = hostPlatform.darwinMinVersion;
      # Libraries come only from the derivations below.
      PKG_CONFIG_LIBDIR = "";
    }
    // prev.env or { };
    strictDeps = true;
    __structuredAttrs = true;
    dontStrip = true;
  }) stdenvNoCC;

  # A nixpkgs Meson package, built static with this stdenv.
  static =
    pkg: args: mesonFlags:
    (pkg.override ({ stdenv = stdenvAdapters.makeStaticLibraries stdenv; } // args)).overrideAttrs
      (prev: {
        mesonFlags = prev.mesonFlags ++ mesonFlags;
      });

  opus = (libopus.override { inherit stdenv; }).overrideAttrs (prev: {
    mesonFlags = prev.mesonFlags ++ [
      (lib.mesonEnable "tests" false)
      (lib.mesonEnable "extra-programs" false)
    ];
    env = (prev.env or { }) // {
      LDFLAGS = "-fuse-ld=lld -Wl,-headerpad_max_install_names -Wl,-S";
    };
    # Meson on a Mac installs a library under its store path.
    postInstall = (prev.postInstall or "") + ''
      llvm-install-name-tool -id @rpath/libopus.0.dylib $out/lib/libopus.0.dylib
    '';
  });

  # nixpkgs' libvpx names no target past macOS 10.10.
  vpx = stdenv.mkDerivation {
    inherit (libvpx)
      pname
      version
      src
      postPatch
      nativeBuildInputs
      ;
    configurePlatforms = [ ];
    preConfigure = ''
      export LD="$CC"
    '';
    configureFlags = [
      (
        # libvpx's Darwin targets for iOS pick their own compiler and SDK, so
        # iOS takes its generic arm64 one, which compiles with the compiler as
        # given, as nsgo-media's own build does.
        if hostPlatform.isiOS then
          "--target=arm64-linux-gcc"
        else
          # Darwin's kernel major runs nine ahead of macOS's.
          "--target=${hostPlatform.darwinArch}-darwin${
            toString (lib.toInt (lib.versions.major hostPlatform.darwinMinVersion) + 9)
          }-gcc"
      )
      (lib.enableFeature false "shared")
      (lib.enableFeature true "static")
      (lib.enableFeature true "pic")
      (lib.enableFeature true "vp8")
      (lib.enableFeature true "vp9")
      (lib.enableFeature true "vp9-highbitdepth")
      (lib.enableFeature false "examples")
      (lib.enableFeature false "tools")
      (lib.enableFeature false "docs")
      (lib.enableFeature false "unit-tests")
    ];
    # libvpx embeds its configure flags, --prefix among them.
    postConfigure = "remove-references-to -t $out vpx_config.c";
  };

  # @available compiles to compiler-rt's availability check, which nixpkgs
  # builds only with its Darwin toolchain.
  availability = stdenv.mkDerivation {
    pname = "compiler-rt-availability";
    inherit (llvm.compiler-rt) version src;
    buildPhase = ''
      $CC -O2 -c compiler-rt/lib/builtins/os_version_check.c -o os_version_check.o
      $AR rcs ${availabilityLib} os_version_check.o
    '';
    installPhase = "install -Dm644 -t $out/lib ${availabilityLib}";
  };

in
stdenv.mkDerivation (finalAttrs: {
  pname = "crychic-ffmpeg";
  inherit (finalAttrs.passthru.reference) version src patches;

  outputs = [
    "lib"
    "dev"
    "out"
  ];

  nativeBuildInputs = [
    buildPackages.perl
    # FFmpeg's configure builds a tool for the build machine.
    buildPackages.stdenv.cc
  ];

  env.PKG_CONFIG_LIBDIR = lib.makeSearchPath "lib/pkgconfig" (
    map lib.getDev finalAttrs.passthru.libraries
  );

  configurePlatforms = [ ];
  dontAddStaticConfigureFlags = true;
  dontAddDisableDepTrack = true;
  # FFmpeg's configure takes none of the directories stdenv passes.
  setOutputFlags = false;
  configureFlags =
    let
      inherit (finalAttrs) env;
      # These replace the reference's flags of the same name, which name its
      # toolchain and outputs.
      own = {
        cross-prefix = "";
        host-cc = "cc";
        cc = env.CC;
        cxx = env.CXX;
        objcc = env.CC;
        ld = env.CC;
        ar = env.AR;
        nm = env.NM;
        ranlib = env.RANLIB;
        strip = env.STRIP;
        pkg-config = "pkg-config";
        pkg-config-flags = "--static";
        libdir = "${placeholder "lib"}/lib";
        incdir = "${placeholder "dev"}/include";
        pkgconfigdir = "${placeholder "dev"}/lib/pkgconfig";
        datadir = "${placeholder "out"}/share/ffmpeg";
        # Each library finds its siblings wherever the app puts them: beside
        # it on a Mac, and on iOS in the frameworks beside its own, whose
        # longer install names postInstall writes. -S leaves out the debug
        # map, whose paths would keep the sources.
        install-name-dir = "@rpath";
        extra-ldflags = lib.concatStringsSep " " (
          [ env.LDFLAGS ]
          ++ (
            if hostPlatform.isiOS then
              [
                "-Wl,-rpath,@loader_path/.."
                "-Wl,-headerpad_max_install_names"
              ]
            else
              [ "-Wl,-rpath,@loader_path" ]
          )
          ++ [ "-Wl,-S" ]
        );
        extra-libs = "${finalAttrs.passthru.availability}/lib/${availabilityLib}";
      }
      # FFmpeg's configure knows iOS as Darwin.
      // lib.optionalAttrs hostPlatform.isiOS { target_os = "darwin"; };
    in
    lib.filter (
      flag: !lib.any (name: lib.hasPrefix "--${name}=" flag) (lib.attrNames own)
    ) finalAttrs.passthru.reference.configureFlags
    ++ lib.cli.toCommandLineGNU { } own
    ++ [
      (lib.enableFeature true "videotoolbox")
      (lib.enableFeature true "audiotoolbox")
    ];

  # As nixpkgs' FFmpeg does: the libraries embed the configure flags.
  postConfigure = "remove-references-to ${
    lib.concatMapStringsSep " " (o: "-t ${o}") (
      map placeholder finalAttrs.outputs
      ++ [
        finalAttrs.passthru.availability
        buildPackages.stdenv.cc
      ]
    )
  } config.h";

  enableParallelBuilding = true;

  postInstall =
    "install -Dm755 -t $lib/lib ${lib.getLib opus}/lib/libopus.0.dylib\n"
    + callPackage ./licenses.nix { } finalAttrs finalAttrs.passthru.libraries
    + lib.optionalString hostPlatform.isiOS ''
      # An iOS app carries each library as lib<name>.framework/lib<name>, as
      # nsgo-media loads it, and its siblings link it by that name.
      for dylib in $(find $lib/lib -regex '.*/lib[a-z]+\.[0-9]+\.dylib'); do
        name=$(basename "$dylib")
        name=''${name%%.*}
        binary=$lib/Frameworks/$name.framework/$name
        install -Dm755 "$dylib" "$binary"
        args=(-id "@rpath/$name.framework/$name")
        for peer in $(llvm-otool -L "$binary" | grep -o '@rpath/lib[a-z]*\.[0-9]*\.dylib'); do
          peerName=$(basename "$peer")
          peerName=''${peerName%%.*}
          args+=(-change "$peer" "@rpath/$peerName.framework/$peerName")
        done
        llvm-install-name-tool "''${args[@]}" "$binary"
      done
    '';

  # The bundle takes only the libraries; dev keeps linking the static
  # dependencies.
  outputChecks.lib.disallowedReferences =
    sdkPaths ++ [ finalAttrs.passthru.availability ] ++ finalAttrs.passthru.libraries;

  passthru = {
    # crychic-ffmpeg's configuration for this platform. Only its flags are
    # used, since building it needs nixpkgs' Darwin toolchain.
    reference = callPackage ./package.nix { };
    inherit availability;
    # The bundle carries copies of these: libopus beside FFmpeg's libraries,
    # the others linked in statically.
    libraries = [
      opus
      # Only dav1d's command-line tool uses xxhash.
      (static dav1d { xxhash = null; } [ (lib.mesonBool "enable_tests" false) ])
      vpx
    ];
  };

  meta = finalAttrs.passthru.reference.meta // {
    description = "FFmpeg 9 libraries for nsgo-media in a Mac or iOS app bundle";
    platforms = lib.platforms.darwin;
  };
})
