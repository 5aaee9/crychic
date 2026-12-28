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
          pkgs = crychicPkgs;
          nativePackages = self.packages;
        };

        crychicPkgs = pkgs.extend (import ./pkgs { inherit (self) sourceInfo; });

        releaseFiles = pkgs.callPackage ./dist/files.nix { inherit distribution; };

        releaseApps = import ./release {
          pkgs = crychicPkgs;
          inherit distribution releaseFiles;
          inherit (config.packages) dist;
        };

        devApps = import ./dev/apps.nix {
          pkgs = crychicPkgs;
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
      // lib.concatMapAttrs (
        system: lib.mapAttrs' (format: lib.nameValuePair "crychic-${format}-${system}")
      ) distribution
      // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
        # On a Mac nsgo packages with Xcode, which the sandbox does not have.
        crychic-ipa-aarch64-ios = crychicPkgs.callPackage ./dist/ios/ipa.nix { };
      };

      overlayAttrs = { inherit (crychicPkgs) crychic; };
    };
}
