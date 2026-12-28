{
  lib,
  makeSetupHook,
  pkgsBuildBuild,
}:

# Builds Rust's std for the target from source, with the build platform's
# cached rustc and cargo, so no cross rustc is built for the target.
makeSetupHook {
  name = "cargo-build-std-hook";
  propagatedBuildInputs = [
    pkgsBuildBuild.rustc-unwrapped
    pkgsBuildBuild.cargo
  ];
  substitutions = {
    inherit (pkgsBuildBuild.rustPlatform) rustLibSrc rustLibVendorSrc;
  };
  meta.description = "Builds a Rust package's std from source with the build platform's toolchain";
} ./cargo-build-std-hook.sh
