{
  pkgs,
  nativePackages,
}:

pkgs.lib.mapAttrs
  (
    system: target:
    let
      unwrapped = target.crychic-unwrapped.override { forDistribution = true; };
      callTarget = target.newScope { crychic-unwrapped = unwrapped; };
    in
    {
      inherit unwrapped;
    }
    // {
      darwin = rec {
        app = callTarget ./darwin/app.nix { };
        dmg = callTarget ./darwin/dmg.nix { crychic-app = app; };
      };
      linux = rec {
        flatpak = callTarget ./linux/flatpak.nix { };
        appimage = callTarget ./linux/appimage.nix {
          # Native GTK and GStreamer come from the binary cache; cross builds do not.
          inherit (nativePackages.${system}) crychic;
        };
        deb = callTarget ./linux/deb.nix { };
        rpm = callTarget ./linux/rpm.nix { inherit deb; };
        tarball = callTarget ./linux/tarball.nix { };
        pacman = callTarget ./linux/pacman.nix { inherit tarball; };
      };
      windows.setup = callTarget ./windows/installer.nix { };
      android.apk = callTarget ./android/apk.nix { };
    }
    .${unwrapped.os}
  )
  {
    x86_64-linux = pkgs.pkgsCross.gnu64;
    aarch64-linux = pkgs.pkgsCross.aarch64-multiplatform;
    inherit (pkgs.pkgsCross) x86_64-windows aarch64-windows aarch64-darwin;
    aarch64-android = pkgs.pkgsCross.aarch64-android-prebuilt;
  }
