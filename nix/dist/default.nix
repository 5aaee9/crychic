{
  pkgs,
  tools,
  sourceInfo,
  nativePackages,
}:

pkgs.lib.genAttrs
  [
    "x86_64-linux"
    "aarch64-linux"
    "x86_64-windows"
    "aarch64-windows"
    "aarch64-darwin"
  ]
  (
    crossSystem:
    let
      target = import pkgs.path {
        localSystem = pkgs.stdenv.buildPlatform;
        inherit crossSystem;
      };
      unwrapped = target.callPackage ../pkgs/crychic/unwrapped.nix {
        forDistribution = true;
        inherit sourceInfo;
      };
      callTarget = target.newScope { crychic-unwrapped = unwrapped; };
    in
    {
      inherit unwrapped;
    }
    // {
      darwin = rec {
        app = callTarget ./darwin/app.nix { };
        dmg = callTarget ./darwin/dmg.nix {
          crychic-app = app;
          inherit (tools) libdmg-hfsplus;
        };
      };
      linux = rec {
        flatpak = pkgs.callPackage ./linux/flatpak.nix { inherit unwrapped; };
        appimage = tools.callPackage ./linux/appimage.nix {
          inherit unwrapped;
          inherit (nativePackages.${crossSystem}) crychic;
        };
        deb = callTarget ./linux/deb.nix { };
        rpm = pkgs.callPackage ./linux/rpm.nix { inherit unwrapped deb; };
        tarball = callTarget ./linux/tarball.nix { };
        pacman = callTarget ./linux/pacman.nix { inherit tarball; };
      };
      windows = {
        setup = callTarget ./windows/installer.nix { };
        # One thread keeps the compressed portable executable reproducible.
        exe-zst = pkgs.runCommand "${unwrapped.releasePrefix}.exe.zst" {
          nativeBuildInputs = [ pkgs.zstd ];
        } "zstd -19 --single-thread -q ${unwrapped}/bin/crychic.exe -o $out";
      };
    }
    .${target.stdenv.hostPlatform.parsed.kernel.name}
  )
