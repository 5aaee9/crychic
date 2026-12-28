{
  lib,
  stdenv,
  callPackage,
  rustPlatform,
  rustc,
  cargo,
}:

let
  inherit (stdenv.hostPlatform) isDarwin;
in
stdenv.mkDerivation (finalAttrs: {
  pname = "crychic-tinyasr";
  version = "0.1.0-unstable-${finalAttrs.src.date}";

  __structuredAttrs = true;
  strictDeps = true;

  src = callPackage ./source.nix { };

  nativeBuildInputs = [
    rustPlatform.cargoBuildHook
    rustPlatform.cargoInstallHook
    rustc
    cargo
  ];

  cargoBuildType = "release";
  cargoBuildFeatures = [
    "std"
    "c-api"
  ];

  # Build a dynamic library for purego; upstream defaults to staticlib/rlib.
  postPatch = ''
    substituteInPlace Cargo.toml \
      --replace-fail 'crate-type = ["rlib", "staticlib"]' 'crate-type = ["cdylib"]'
  '';

  preBuild = ''
    export RUSTFLAGS="''${RUSTFLAGS:-} --remap-path-prefix=$TMPDIR=/build --remap-path-prefix=$PWD=/src"
  ''
  + lib.optionalString isDarwin ''
    export RUSTFLAGS="$RUSTFLAGS -C link-arg=-Wl,-install_name,@rpath/libtinyasr.dylib"
  '';

  postInstall = ''
    install -Dm644 -t "$out/include" include/tinyasr.h include/tinylid.h
    install -Dm644 LICENSE "$out/share/licenses/crychic-tinyasr/LICENSE"
  '';

  meta = {
    description = "TinyASR speech recognition dynamic library for Crychic";
    homepage = "https://github.com/dkaraush/tinyasr";
    license = lib.licenses.gpl3Plus;
    platforms = lib.platforms.linux ++ lib.platforms.darwin ++ lib.platforms.windows;
  };
})
