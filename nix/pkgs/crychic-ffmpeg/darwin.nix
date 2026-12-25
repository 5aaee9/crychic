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

# crychic-ffmpeg for a Mac app bundle. The app carries FFmpeg in
# Contents/Frameworks, so its libraries must name each other by @rpath and
# link Opus, libvpx and dav1d in statically, where nixpkgs' builds link every
# library by store path. nixpkgs also has no Darwin toolchain on Linux, so
# clang, ld64.lld and Apple's SDK build nixpkgs' sources here, on Linux and
# on a Mac alike, with the flags nixpkgs gives them for this platform.
let
  inherit (stdenvNoCC) hostPlatform;
  llvm = buildPackages.llvmPackages;
  sdk = buildPackages.apple-sdk_15.src;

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
      CC = "clang -target ${hostPlatform.config}";
      CXX = "clang++ -target ${hostPlatform.config}";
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
      # Darwin's kernel major runs nine ahead of macOS's.
      "--target=${hostPlatform.darwinArch}-darwin${
        toString (lib.toInt (lib.versions.major hostPlatform.darwinMinVersion) + 9)
      }-gcc"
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
      $AR rcs libclang_rt.osx.a os_version_check.o
    '';
    installPhase = "install -Dm644 -t $out/lib libclang_rt.osx.a";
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
        # Each library finds its siblings wherever the app puts them; -S
        # leaves out the debug map, whose paths would keep the sources.
        install-name-dir = "@rpath";
        extra-ldflags = "${env.LDFLAGS} -Wl,-rpath,@loader_path -Wl,-S";
        extra-libs = "${finalAttrs.passthru.availability}/lib/libclang_rt.osx.a";
      };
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

  postInstall = callPackage ./licenses.nix { } finalAttrs.passthru.libraries;

  # The bundle takes only the libraries; dev keeps linking the static
  # dependencies.
  outputChecks.lib.disallowedReferences = [
    sdk
    finalAttrs.passthru.availability
  ]
  ++ finalAttrs.passthru.libraries;

  passthru = {
    # crychic-ffmpeg's configuration for this platform. Only its flags are
    # used, since building it needs nixpkgs' Darwin toolchain.
    reference = callPackage ./package.nix { };
    inherit availability;
    # Linked in statically, so the bundle carries only FFmpeg's libraries.
    libraries = [
      (static libopus { } [
        (lib.mesonEnable "tests" false)
        (lib.mesonEnable "extra-programs" false)
      ])
      # Only dav1d's command-line tool uses xxhash.
      (static dav1d { xxhash = null; } [ (lib.mesonBool "enable_tests" false) ])
      vpx
    ];
  };

  meta = finalAttrs.passthru.reference.meta // {
    description = "FFmpeg 9 libraries for nsgo-media in a Mac app bundle";
    platforms = lib.platforms.darwin;
  };
})
