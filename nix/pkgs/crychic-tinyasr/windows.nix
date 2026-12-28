{
  stdenvNoCC,
  pkgsCross,
  lib,
}:

let
  pkgs =
    if stdenvNoCC.hostPlatform.isAarch64 then
      pkgsCross.mingw-ucrt-aarch64
    else
      pkgsCross.mingw-ucrt-x86_64-llvm;
in
(pkgs.callPackage ./package.nix { }).overrideAttrs (old: {
  allowedReferences = [ ];
  meta = old.meta // {
    description = "TinyASR speech recognition DLL for Windows";
    platforms = lib.platforms.windows;
  };
})
