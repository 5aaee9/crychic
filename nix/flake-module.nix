{ self, lib, ... }@top:
{
  perSystem =
    {
      config,
      pkgs,
      distribution,
      crychicPkgs,
      devApps,
      releaseApps,
      releaseFiles,
      ...
    }:
    {
      _module.args = {
        distribution = import ./dist {
          inherit pkgs;
          tools = crychicPkgs;
          inherit (self) sourceInfo;
          nativePackages = self.packages;
        };

        crychicPkgs = import ./pkgs {
          inherit pkgs;
          inherit (self) sourceInfo;
        };

        releaseFiles = pkgs.callPackage ./dist/files.nix { inherit distribution; };

        releaseApps = import ./release {
          tools = crychicPkgs;
          inherit distribution releaseFiles;
          inherit (config.packages) dist;
        };

        devApps = import ./dev/apps.nix {
          tools = crychicPkgs;
          inputs = top.config.partitions.dev.extraInputs;
        };
      };

      apps = lib.mapAttrs (_: package: {
        type = "app";
        program = lib.getExe package;
        meta.description = package.meta.description or package.name;
      }) (lib.filterAttrs (_: lib.meta.availableOn pkgs.stdenv.hostPlatform) (releaseApps // devApps));

      packages = {
        inherit (crychicPkgs) crychic crychic-unwrapped;
        default = crychicPkgs.crychic;

        dist = pkgs.linkFarm "crychic-${crychicPkgs.crychic-unwrapped.version}-dist" releaseFiles.entries;
      }
      // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
        screenshots = crychicPkgs.callPackage ./dev/screenshots { };
      }
      // lib.concatMapAttrs (
        system: lib.mapAttrs' (format: lib.nameValuePair "crychic-${format}-${system}")
      ) distribution;

      overlayAttrs = { inherit (crychicPkgs) crychic; };
    };
}
