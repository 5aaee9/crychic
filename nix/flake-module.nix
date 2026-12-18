{ self, lib, ... }:
{
  perSystem =
    {
      config,
      pkgs,
      distribution,
      ...
    }:
    {
      # Release builds, cross-compiled by Go.
      _module.args.distribution =
        lib.genAttrs
          [
            "x86_64-linux"
            "aarch64-linux"
            "x86_64-windows"
            "aarch64-windows"
            "aarch64-darwin"
          ]
          (
            crossSystem:
            (import pkgs.path {
              localSystem = pkgs.stdenv.buildPlatform;
              inherit crossSystem;
            }).callPackage
              ./unwrapped.nix
              {
                forDistribution = true;
                inherit (self) sourceInfo;
              }
          );

      packages = {
        native-release = pkgs.callPackage ./native-release.nix {
          inherit (config.packages)
            crychic-unwrapped
            crychic-deb-x86_64-linux
            crychic-deb-aarch64-linux
            crychic-rpm-x86_64-linux
            crychic-rpm-aarch64-linux
            crychic-pacman-x86_64-linux
            crychic-pacman-aarch64-linux
            ;
        };
        publish-flatpak = pkgs.callPackage ./publish-flatpak.nix { };
        flatpak-release = pkgs.callPackage ./flatpak-release.nix {
          inherit (config.packages)
            publish-flatpak
            crychic-unwrapped
            crychic-flatpak-x86_64-linux
            crychic-flatpak-aarch64-linux
            ;
        };
        publish-feed = pkgs.callPackage ./publish-feed.nix { inherit (config.packages) crychic-unwrapped; };
        sign-updates = pkgs.callPackage ./sign-updates.nix {
          inherit distribution;
          inherit (config.packages) crychic-unwrapped;
        };
        crychic-unwrapped = pkgs.callPackage ./unwrapped.nix {
          inherit (self) sourceInfo;
        };
        crychic = pkgs.callPackage ./package.nix { inherit (config.packages) crychic-unwrapped; };
        crychic-pkgbuild = pkgs.callPackage ./arch-pkgbuild.nix {
          inherit (config.packages) crychic-unwrapped;
          tarballX86_64 = distribution.x86_64-linux.tarball;
          tarballAarch64 = distribution.aarch64-linux.tarball;
        };
        crychic-source-pkgbuild = pkgs.callPackage ./arch-pkgbuild.nix {
          inherit (config.packages) crychic-unwrapped;
          variant = "source";
        };
        crychic-git-pkgbuild = pkgs.callPackage ./arch-pkgbuild.nix {
          inherit (config.packages) crychic-unwrapped;
          variant = "git";
        };
        default = config.packages.crychic;

        dist = pkgs.linkFarm "crychic-${config.packages.crychic-unwrapped.version}-dist" (
          lib.concatMap (unwrapped: unwrapped.releases) (lib.attrValues distribution)
          ++
            map
              (system: {
                name = "${distribution.${system}.releasePrefix}.AppImage";
                path = "${config.packages."crychic-appimage-${system}"}/crychic.AppImage";
              })
              [
                "x86_64-linux"
                "aarch64-linux"
              ]
          ++ [
            {
              name = "PKGBUILD";
              path = "${config.packages.crychic-pkgbuild}/PKGBUILD";
            }
          ]
        );
      }
      // lib.mapAttrs' (crossSystem: lib.nameValuePair "crychic-unwrapped-${crossSystem}") distribution
      // lib.concatMapAttrs (
        crossSystem: unwrapped:
        lib.optionalAttrs unwrapped.stdenv.hostPlatform.isDarwin {
          "crychic-app-${crossSystem}" = unwrapped.app;
          "crychic-dmg-${crossSystem}" = unwrapped.dmg;
        }
        // lib.optionalAttrs unwrapped.stdenv.hostPlatform.isLinux {
          "crychic-flatpak-${crossSystem}" = pkgs.callPackage ./flatpak.nix { inherit unwrapped; };
          "crychic-appimage-${crossSystem}" = pkgs.callPackage ./appimage.nix {
            inherit unwrapped;
            inherit (self.packages.${crossSystem}) crychic;
          };
          "crychic-deb-${crossSystem}" = unwrapped.deb;
          "crychic-rpm-${crossSystem}" = pkgs.callPackage ./rpm-package.nix { inherit unwrapped; };
          "crychic-tarball-${crossSystem}" = unwrapped.tarball;
          "crychic-pacman-${crossSystem}" = unwrapped.pacman;
        }
        // lib.optionalAttrs unwrapped.stdenv.hostPlatform.isWindows {
          "crychic-setup-${crossSystem}" = unwrapped.setup;
        }
      ) distribution;

      overlayAttrs = {
        inherit (config.packages) crychic;
      };
    };
}
