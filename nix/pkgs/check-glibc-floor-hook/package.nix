{
  lib,
  makeSetupHook,
  llvmPackages,
}:

makeSetupHook {
  name = "check-glibc-floor-hook";
  substitutions = {
    objdump = lib.getExe' llvmPackages.llvm "llvm-objdump";
    # RHEL 9's, older than any distribution with the Linux packages' GTK 4.14
    # and libva 2.21.
    glibcFloor = "2.34";
  };
  meta.description = "Fails a build whose ELF files need a glibc newer than the Linux packages require";
} ./check-glibc-floor-hook.sh
