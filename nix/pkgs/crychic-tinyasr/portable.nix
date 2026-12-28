{
  lib,
  callPackage,
  pkgsZig,
  buildPackages,
  patchelf,
}:

# crychic-tinyasr for Linux packages (deb, rpm, pacman, tarball, flatpak,
# AppImage), linked through Zig's glibc stubs so it runs on distributions down
# to glibcFloor without Nix store references.
let
  llvm = buildPackages.llvmPackages.llvm;
  glibcFloor = "2.34";
  target = pkgsZig.stdenv.hostPlatform.rust.rustcTargetSpec;
  zigCc = "${pkgsZig.stdenv.cc}/bin/${pkgsZig.stdenv.cc.targetPrefix}cc";
  # rustc passes the Cortex-A53 erratum 843419 workaround on aarch64, and
  # zig cc rejects it. cargo-zigbuild drops both spellings the same way
  # (src/zig/linker_args.rs).
  linker = buildPackages.writeShellScript "zig-cc-linker" ''
    args=()
    for arg in "$@"; do
      case $arg in
        -Wl,--fix-cortex-a53-843419 | -mfix-cortex-a53-843419) ;;
        *) args+=("$arg") ;;
      esac
    done
    exec ${zigCc} "''${args[@]}"
  '';
in
(callPackage ./package.nix { stdenv = pkgsZig.stdenv; }).overrideAttrs (old: {
  pname = "crychic-tinyasr-portable";

  nativeBuildInputs = (old.nativeBuildInputs or [ ]) ++ [
    llvm
    patchelf
  ];

  # Reuse the cached rustc/cargo/cargoBuildHook and point only the target
  # linker at Zig's glibc-stub wrapper via Cargo --config (highest precedence).
  cargoBuildFlags = (old.cargoBuildFlags or [ ]) ++ [
    "--config"
    "target.${target}.linker=\"${linker}\""
  ];

  dontStrip = true;

  postFixup = (old.postFixup or "") + ''
    so="$out/lib/libtinyasr.so"
    llvm-strip --strip-unneeded "$so"
    patchelf --set-rpath '$ORIGIN' --set-soname libtinyasr.so "$so"
    newest=$(llvm-objdump -T "$so" | grep -o 'GLIBC_2\.[0-9]*' | sort -uV | tail -n1 || true)
    if [[ -n $newest && $(printf '%s\n' "$newest" GLIBC_${glibcFloor} | sort -V | tail -n1) != GLIBC_${glibcFloor} ]]; then
      echo "$so needs $newest, newer than glibc ${glibcFloor}" >&2
      exit 1
    fi
  '';

  allowedReferences = [ ];

  meta = old.meta // {
    description = "TinyASR speech recognition library for portable Linux packages";
    platforms = lib.platforms.linux;
  };
})
