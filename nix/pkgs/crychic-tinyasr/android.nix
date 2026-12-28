{
  lib,
  stdenv,
  stdenvNoCC,
  callPackage,
  buildPackages,
  pkgsBuildBuild,
}:

# crychic-tinyasr for Android. Cross-builds using the NDK compiler and
# pkgsBuildBuild's Rust with build-std to avoid building a cross rustc/cargo
# (matching darwin.nix).
let
  inherit (stdenvNoCC) hostPlatform;
  target = hostPlatform.rust.rustcTargetSpec;
  targetEnv = hostPlatform.rust.cargoEnvVarTarget;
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
  ];

  env = {
    RUSTC_BOOTSTRAP = "1";
    __CARGO_TESTS_ONLY_SRC_ROOT = pkgsBuildBuild.rustPlatform.rustLibSrc;
  };

  # Build a dynamic library for purego; upstream defaults to staticlib/rlib.
  postPatch = ''
    substituteInPlace Cargo.toml \
      --replace-fail 'crate-type = ["rlib", "staticlib"]' 'crate-type = ["cdylib"]'
  '';

  buildPhase = ''
    runHook preBuild
    export HOME="$TMPDIR"
    export CARGO_HOME="$TMPDIR/cargo"
    mkdir -p "$CARGO_HOME"
    export CARGO_TARGET_${targetEnv}_LINKER="${stdenv.cc}/bin/${stdenv.cc.targetPrefix}cc"
    # build-std compiles std and its vendored crates from the store; remap those
    # paths so panic locations do not keep them as runtime references.
    export RUSTFLAGS="--remap-path-prefix=$TMPDIR=/build --remap-path-prefix=$PWD=/src --remap-path-prefix=${pkgsBuildBuild.rustPlatform.rustLibSrc}=/rustlib/src --remap-path-prefix=${pkgsBuildBuild.rustPlatform.rustLibVendorSrc}=/rustlib/vendor -C link-arg=-Wl,-soname,libtinyasr.so"
    cat > "$CARGO_HOME/config.toml" <<EOF
    [source.crates-io]
    replace-with = "vendored-sources"
    [source.vendored-sources]
    directory = "${pkgsBuildBuild.rustPlatform.rustLibVendorSrc}"
    EOF
    cargo build --release --offline -j "$NIX_BUILD_CORES" -Z build-std=std,panic_abort --target ${target} --features "std,c-api"
    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall
    install -Dm755 "target/${target}/release/libtinyasr.so" "$out/lib/libtinyasr.so"
    install -Dm644 -t "$out/include" include/tinyasr.h include/tinylid.h
    install -Dm644 LICENSE "$out/share/licenses/crychic-tinyasr/LICENSE"
    runHook postInstall
  '';

  dontStrip = true;
  allowedReferences = [ ];

  meta = {
    description = "TinyASR speech recognition dynamic library for Android";
    homepage = "https://github.com/dkaraush/tinyasr";
    license = lib.licenses.gpl3Plus;
    platforms = lib.platforms.linux;
  };
})
