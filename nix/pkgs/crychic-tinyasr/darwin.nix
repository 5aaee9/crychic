{
  lib,
  stdenvNoCC,
  callPackage,
  buildPackages,
  pkgsBuildBuild,
}:

# crychic-tinyasr for macOS app bundles. Cross-builds on Linux using unwrapped
# clang/lld, Apple's SDK, and pkgsBuildBuild's Rust with build-std (matching
# crychic-ffmpeg/darwin.nix without pulling nixpkgs' Darwin cctools).
let
  inherit (stdenvNoCC) hostPlatform;
  llvm = buildPackages.llvmPackages;
  sdk = buildPackages.apple-sdk_15.src;
  target = hostPlatform.rust.rustcTargetSpec;
  targetEnv = hostPlatform.rust.cargoEnvVarTarget;
  isCross = !stdenvNoCC.buildPlatform.isDarwin;
in
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-tinyasr";
  version = "0.1.0-unstable-${finalAttrs.src.date}";

  __structuredAttrs = true;
  strictDeps = true;

  src = callPackage ./source.nix { };

  nativeBuildInputs = [
    pkgsBuildBuild.rustc-unwrapped
    pkgsBuildBuild.cargo
    # Cargo build scripts for -Z build-std link for the build machine.
    buildPackages.stdenv.cc
    (lib.getBin llvm.clang-unwrapped)
    (lib.getBin llvm.lld)
    (lib.getBin llvm.llvm)
  ];

  env = {
    SDKROOT = sdk;
    ${hostPlatform.darwinMinVersionVariable} = hostPlatform.darwinMinVersion;
  }
  // lib.optionalAttrs isCross {
    RUSTC_BOOTSTRAP = "1";
    __CARGO_TESTS_ONLY_SRC_ROOT = pkgsBuildBuild.rustPlatform.rustLibSrc;
  };

  postPatch = ''
    substituteInPlace Cargo.toml \
      --replace-fail 'crate-type = ["rlib", "staticlib"]' 'crate-type = ["cdylib"]'
  '';

  buildPhase = ''
    runHook preBuild
    export HOME="$TMPDIR"
    export CARGO_HOME="$TMPDIR/cargo"
    cat > "$TMPDIR/cc-darwin" <<EOF
    #!/bin/sh
    exec ${lib.getExe' (lib.getBin llvm.clang-unwrapped) "clang"} -target ${hostPlatform.config} -fuse-ld=lld -isysroot "${sdk}" "\$@"
    EOF
    chmod +x "$TMPDIR/cc-darwin"
    export CARGO_TARGET_${targetEnv}_LINKER="$TMPDIR/cc-darwin"
    export RUSTFLAGS="--remap-path-prefix=$TMPDIR=/build --remap-path-prefix=$PWD=/src -C link-arg=-Wl,-install_name,@rpath/libtinyasr.dylib -C link-arg=-Wl,-S"
  ''
  + lib.optionalString isCross ''
    mkdir -p "$CARGO_HOME"
    # build-std compiles std and its vendored crates from the store; remap those
    # paths so panic locations do not keep them as runtime references.
    export RUSTFLAGS="$RUSTFLAGS --remap-path-prefix=${pkgsBuildBuild.rustPlatform.rustLibSrc}=/rustlib/src --remap-path-prefix=${pkgsBuildBuild.rustPlatform.rustLibVendorSrc}=/rustlib/vendor"
    cat > "$CARGO_HOME/config.toml" <<EOF
    [source.crates-io]
    replace-with = "vendored-sources"
    [source.vendored-sources]
    directory = "${pkgsBuildBuild.rustPlatform.rustLibVendorSrc}"
    EOF
    cargo build --release --offline -j "$NIX_BUILD_CORES" -Z build-std=std,panic_abort --target ${target} --features "std,c-api"
  ''
  + lib.optionalString (!isCross) ''
    cargo build --release --offline -j "$NIX_BUILD_CORES" --target ${target} --features "std,c-api"
  ''
  + ''
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    install -Dm755 "target/${target}/release/libtinyasr.dylib" "$out/lib/libtinyasr.dylib"
    install -Dm644 -t "$out/include" include/tinyasr.h include/tinylid.h
    install -Dm644 LICENSE "$out/share/licenses/crychic-tinyasr/LICENSE"
    runHook postInstall
  '';

  dontStrip = true;
  allowedReferences = [ ];

  meta = {
    description = "TinyASR speech recognition library for macOS app bundles";
    homepage = "https://github.com/dkaraush/tinyasr";
    license = lib.licenses.gpl3Plus;
    platforms = lib.platforms.darwin;
  };
})
