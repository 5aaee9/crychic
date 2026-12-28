{
  lib,
  callPackage,
  pkgsBuildBuild,
  cargoBuildStdHook,
}:

# crychic-tinyasr for Android, linked by the NDK's compiler. std builds from
# source with the build platform's Rust, as in darwin.nix, so no cross rustc
# is built.
(callPackage ./package.nix {
  inherit (pkgsBuildBuild) cargo;
  rustc = pkgsBuildBuild.rustc-unwrapped;
}).overrideAttrs
  (old: {
    nativeBuildInputs = old.nativeBuildInputs ++ [ cargoBuildStdHook ];

    preBuild = old.preBuild + ''
      export RUSTFLAGS="$RUSTFLAGS -C link-arg=-Wl,-soname,libtinyasr.so"
    '';

    dontStrip = true;
    allowedReferences = [ ];

    meta = old.meta // {
      description = "TinyASR speech recognition dynamic library for Android";
      platforms = lib.platforms.linux;
    };
  })
