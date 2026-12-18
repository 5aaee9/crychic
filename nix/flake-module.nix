{ self, lib, ... }@top:
{
  perSystem =
    {
      config,
      pkgs,
      distribution,
      crychicTools,
      devApps,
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
              ./pkgs/crychic/unwrapped.nix
              {
                forDistribution = true;
                inherit (self) sourceInfo;
                inherit (crychicTools) libdmg-hfsplus;
              }
          );

      _module.args.crychicTools = import ./pkgs/default.nix {
        inherit pkgs distribution;
        inherit (config) packages;
      };

      _module.args.devApps = import ./dev/apps.nix {
        tools = crychicTools;
        inherit (config.packages.crychic-unwrapped) goModules;
        inherit (top.config.partitions.dev.extraInputs) matrix-spec-main;
      };

      apps =
        lib.mapAttrs
          (_: package: {
            type = "app";
            program = lib.getExe package;
            meta.description = package.meta.description or package.name;
          })
          (
            lib.filterAttrs (_: lib.meta.availableOn pkgs.stdenv.hostPlatform) (
              {
                inherit (crychicTools)
                  native-release
                  flatpak-release
                  publish-flatpak
                  publish-feed
                  sign-updates
                  ;
              }
              // devApps
            )
          );

      packages = {
        crychic-unwrapped = pkgs.callPackage ./pkgs/crychic/unwrapped.nix {
          inherit (self) sourceInfo;
          inherit (crychicTools) libdmg-hfsplus;
        };
        crychic = pkgs.callPackage ./pkgs/crychic/package.nix {
          inherit (config.packages) crychic-unwrapped;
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
        );
      }
      // lib.mapAttrs' (crossSystem: lib.nameValuePair "crychic-unwrapped-${crossSystem}") distribution
      // lib.concatMapAttrs (
        crossSystem: unwrapped:
        {
          darwin = {
            "crychic-app-${crossSystem}" = unwrapped.app;
            "crychic-dmg-${crossSystem}" = unwrapped.dmg;
          };
          linux = {
            "crychic-flatpak-${crossSystem}" = pkgs.callPackage ./dist/linux/flatpak.nix { inherit unwrapped; };
            "crychic-appimage-${crossSystem}" = crychicTools.callPackage ./dist/linux/appimage.nix {
              inherit unwrapped;
              inherit (self.packages.${crossSystem}) crychic;
            };
            "crychic-deb-${crossSystem}" = unwrapped.deb;
            "crychic-rpm-${crossSystem}" = pkgs.callPackage ./dist/linux/rpm.nix { inherit unwrapped; };
            "crychic-tarball-${crossSystem}" = unwrapped.tarball;
            "crychic-pacman-${crossSystem}" = unwrapped.pacman;
          };
          windows = {
            "crychic-setup-${crossSystem}" = unwrapped.setup;
          };
        }
        .${unwrapped.stdenv.hostPlatform.parsed.kernel.name}
      ) distribution;

      overlayAttrs = {
        inherit (config.packages) crychic;
      };
    };
}
