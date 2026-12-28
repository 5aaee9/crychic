# shellcheck shell=bash

cargoBuildStdSetup() {
  echo "Executing cargoBuildStdSetup"

  export RUSTC_BOOTSTRAP=1
  export __CARGO_TESTS_ONLY_SRC_ROOT=@rustLibSrc@

  # std's crates come from the toolchain's vendored sources.
  export CARGO_HOME="$NIX_BUILD_TOP/.cargo-build-std"
  mkdir -p "$CARGO_HOME"
  cat >"$CARGO_HOME/config.toml" <<EOF
[source.crates-io]
replace-with = "vendored-sources"
[source.vendored-sources]
directory = "@rustLibVendorSrc@"
EOF

  # std compiles from the store; remap its paths so panic locations do not
  # keep them as run-time references.
  export RUSTFLAGS="${RUSTFLAGS:-} --remap-path-prefix=@rustLibSrc@=/rustlib/src --remap-path-prefix=@rustLibVendorSrc@=/rustlib/vendor"

  appendToVar cargoBuildFlags -Z build-std=std,panic_abort
}

preBuildHooks+=(cargoBuildStdSetup)
