{ self, lib, ... }@top:
{
  perSystem =
    {
      config,
      pkgs,
      distribution,
      crychicTools,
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
                inherit (crychicTools) libdmg-hfsplus;
              }
          );

      _module.args.crychicTools = import ./tools.nix {
        inherit pkgs distribution;
        inherit (config) packages;
      };

      apps =
        lib.mapAttrs
          (_: package: {
            type = "app";
            program = lib.getExe package;
          })
          (
            {
              inherit (crychicTools)
                nsgo
                nilaway
                publish-feed
                sign-updates
                ;
              update-nsgo = crychicTools.nsgo.updateScript;
              update-nilaway = crychicTools.nilaway.updateScript;
              update-libdmg-hfsplus = crychicTools.libdmg-hfsplus.updateScript;
            }
            // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
              inherit (crychicTools) native-release flatpak-release publish-flatpak;
              update-appimage-type2-runtime = crychicTools.appimage-type2-runtime.updateScript;
            }
          )
        // {
          matrix-drift = {
            type = "app";
            program = pkgs.lib.getExe (
              pkgs.writeShellApplication {
                name = "matrix-drift";
                runtimeInputs = [
                  pkgs.go
                  pkgs.gh
                ];
                text = ''
                  export MATRIX_SPEC_MAIN=${top.config.partitions.dev.extraInputs.matrix-spec-main}
                  export CGO_ENABLED=0 GOTOOLCHAIN=auto
                  exec go run ./internal/msc/internal/drift "$@"
                '';
              }
            );
            meta.description = "Compare the Matrix spec and MSC registry with upstream";
          };
        }
        // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          vm = {
            type = "app";
            program = pkgs.lib.getExe (pkgs.callPackage ./dev/vm/cli.nix { });
            meta.description = "Run Crychic scenarios in NixOS VMs";
          };
        };

      packages = {
        crychic-unwrapped = pkgs.callPackage ./unwrapped.nix {
          inherit (self) sourceInfo;
          inherit (crychicTools) libdmg-hfsplus;
        };
        crychic = pkgs.callPackage ./package.nix { inherit (config.packages) crychic-unwrapped; };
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
        lib.optionalAttrs unwrapped.stdenv.hostPlatform.isDarwin {
          "crychic-app-${crossSystem}" = unwrapped.app;
          "crychic-dmg-${crossSystem}" = unwrapped.dmg;
        }
        // lib.optionalAttrs unwrapped.stdenv.hostPlatform.isLinux {
          "crychic-flatpak-${crossSystem}" = pkgs.callPackage ./flatpak.nix { inherit unwrapped; };
          "crychic-appimage-${crossSystem}" = crychicTools.callPackage ./appimage.nix {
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
