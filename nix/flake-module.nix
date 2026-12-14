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
                commit = self.shortRev or self.dirtyShortRev or "";
              }
          );

      packages = {
        crychic-unwrapped = pkgs.callPackage ./unwrapped.nix {
          commit = self.shortRev or self.dirtyShortRev or "";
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
        dist-linux-windows =
          pkgs.linkFarm "crychic-${config.packages.crychic-unwrapped.version}-dist-linux-windows"
            (
              lib.concatMap (unwrapped: unwrapped.releases) (
                lib.filter (unwrapped: !unwrapped.stdenv.hostPlatform.isDarwin) (lib.attrValues distribution)
              )
              ++ [
                {
                  name = "PKGBUILD";
                  path = "${config.packages.crychic-pkgbuild}/PKGBUILD";
                }
              ]
            );
        dist = pkgs.linkFarm "crychic-${config.packages.crychic-unwrapped.version}-dist" (
          lib.concatMap (unwrapped: unwrapped.releases) (lib.attrValues distribution)
          ++ [
            {
              name = "PKGBUILD";
              path = "${config.packages.crychic-pkgbuild}/PKGBUILD";
            }
          ]
        );
      }
      // lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin {
        crychic-apple-translate = config.packages.crychic-unwrapped.appleTranslate;
      }
      // lib.mapAttrs' (crossSystem: lib.nameValuePair "crychic-unwrapped-${crossSystem}") distribution
      // lib.concatMapAttrs (
        crossSystem: unwrapped:
        lib.optionalAttrs unwrapped.stdenv.hostPlatform.isDarwin {
          "crychic-app-${crossSystem}" = unwrapped.app;
          "crychic-dmg-${crossSystem}" = unwrapped.dmg;
        }
        // lib.optionalAttrs unwrapped.stdenv.hostPlatform.isLinux {
          "crychic-deb-${crossSystem}" = unwrapped.deb;
          "crychic-tarball-${crossSystem}" = unwrapped.tarball;
        }
      ) distribution;

      overlayAttrs = {
        inherit (config.packages) crychic;
      };
    };
}
