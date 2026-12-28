{
  lib,
  stdenvNoCC,
  callPackage,
  buildPackages,
  pkgsBuildBuild,
  cargoBuildStdHook,
}:

# crychic-tinyasr for macOS and iOS app bundles. Cross-builds on Linux using
# unwrapped clang/lld, Apple's SDK, and pkgsBuildBuild's Rust with build-std
# (matching crychic-ffmpeg/darwin.nix without pulling nixpkgs' Darwin cctools).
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
  # An iOS app carries it as a framework, as internal/transcription/tinyasr
  # loads it.
  library = if hostPlatform.isiOS then "libtinyasr.framework/libtinyasr" else "libtinyasr.dylib";
  libDir = if hostPlatform.isiOS then "Frameworks" else "lib";
  target = hostPlatform.rust.rustcTargetSpec;
  targetEnv = hostPlatform.rust.cargoEnvVarTarget;
  isCross = !stdenvNoCC.buildPlatform.isDarwin;
  linker = buildPackages.writeShellScript "cc-darwin" ''
    exec ${lib.getExe' (lib.getBin llvm.clang-unwrapped) "clang"} -target ${hostPlatform.config} -fuse-ld=lld -isysroot "${sdk}" "$@"
  '';
in
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-tinyasr";
  version = "0.1.0-unstable-${finalAttrs.src.date}";

  __structuredAttrs = true;
  strictDeps = true;

  src = callPackage ./source.nix { };

  nativeBuildInputs = [
    # Cargo build scripts link for the build machine.
    buildPackages.stdenv.cc
    (lib.getBin llvm.clang-unwrapped)
    (lib.getBin llvm.lld)
    (lib.getBin llvm.llvm)
  ]
  ++ (
    if isCross then
      [ cargoBuildStdHook ]
    else
      [
        pkgsBuildBuild.rustc-unwrapped
        pkgsBuildBuild.cargo
      ]
  );

  env = {
    SDKROOT = sdk;
    ${hostPlatform.darwinMinVersionVariable} = hostPlatform.darwinMinVersion;
    "CARGO_TARGET_${targetEnv}_LINKER" = linker;
  };

  postPatch = ''
    substituteInPlace Cargo.toml \
      --replace-fail 'crate-type = ["rlib", "staticlib"]' 'crate-type = ["cdylib"]'
  '';

  cargoBuildFlags = [
    "--release"
    "--offline"
    "--target"
    target
    "--features"
    "std,c-api"
  ];

  buildPhase = ''
    runHook preBuild
    export RUSTFLAGS="''${RUSTFLAGS:-} --remap-path-prefix=$TMPDIR=/build --remap-path-prefix=$PWD=/src -C link-arg=-Wl,-install_name,@rpath/${library} -C link-arg=-Wl,-S"
    cargo build -j "$NIX_BUILD_CORES" "''${cargoBuildFlags[@]}"
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    install -Dm755 "target/${target}/release/libtinyasr.dylib" "$out/${libDir}/${library}"
    install -Dm644 -t "$out/include" include/tinyasr.h include/tinylid.h
    install -Dm644 LICENSE "$out/share/licenses/crychic-tinyasr/LICENSE"
    runHook postInstall
  '';

  dontStrip = true;
  allowedReferences = [ ];

  meta = {
    description = "TinyASR speech recognition library for macOS and iOS app bundles";
    homepage = "https://github.com/dkaraush/tinyasr";
    license = lib.licenses.gpl3Plus;
    platforms = lib.platforms.darwin;
  };
})
