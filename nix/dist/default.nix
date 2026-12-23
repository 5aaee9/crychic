{
  pkgs,
  tools,
  sourceInfo,
  nativePackages,
}:

pkgs.lib.mapAttrs
  (
    system: target:
    let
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
        flatpak = callTarget ./linux/flatpak.nix { };
        appimage = callTarget ./linux/appimage.nix {
          appimage-type2-runtime = callTarget ../pkgs/appimage-type2-runtime/package.nix { };
          # Native GTK and GStreamer come from the binary cache; cross builds do not.
          inherit (nativePackages.${system}) crychic;
        };
        deb = callTarget ./linux/deb.nix { };
        rpm = callTarget ./linux/rpm.nix { inherit deb; };
        tarball = callTarget ./linux/tarball.nix { };
        pacman = callTarget ./linux/pacman.nix { inherit tarball; };
      };
      windows.setup = callTarget ./windows/installer.nix { };
    }
    .${target.stdenv.hostPlatform.parsed.kernel.name}
  )
  {
    x86_64-linux = pkgs.pkgsCross.gnu64;
    aarch64-linux = pkgs.pkgsCross.aarch64-multiplatform;
    inherit (pkgs.pkgsCross) x86_64-windows aarch64-windows aarch64-darwin;
  }
