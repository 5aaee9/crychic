{ inputs, lib, ... }:
{
  imports = [
    inputs.treefmt-nix.flakeModule
    inputs.git-hooks.flakeModule
    # Per-system NixOS VM scenarios, kept out of checks because they need KVM.
    {
      transposition.vmTests = { };
      perSystem.options.vmTests = lib.mkOption {
        type = lib.types.lazyAttrsOf lib.types.raw;
        default = { };
      };
    }
  ];

  perSystem =
    {
      config,
      pkgs,
      distribution,
      ...
    }:
    let
      inherit (config.packages) crychic;
    in
    {
      treefmt = {
        projectRootFile = "flake.nix";
        programs = {
          nixfmt.enable = true;
          gofmt.enable = true;
        };
        settings.global.excludes = [
          "refs/**"
          "draft/**"
          ".direnv/**"
          "result/**"
          "flake.lock"
        ];
      };

      checks = {
        versions = pkgs.callPackage ./version-check.nix { };
        publish-feed = pkgs.callPackage ./publish-feed-check.nix {
          inherit (config.packages) publish-feed crychic-unwrapped;
        };
        update-manifest = pkgs.callPackage ./update-manifest-check.nix {
          inherit (config.packages) sign-updates crychic-unwrapped;
          inherit distribution;
        };
        # internal/spec/*_gen.go must match what the locked spec inputs generate.
        spec-generated =
          pkgs.runCommand "crychic-spec-generated-check"
            {
              nativeBuildInputs = [ config.packages.crychic-unwrapped.go ];
              src = lib.fileset.toSource {
                root = ../..;
                fileset = lib.fileset.unions [
                  ../../go.mod
                  ../../internal/spec
                ];
              };
              MATRIX_SPEC = inputs.matrix-spec-target;
              MATRIX_SPEC_MAIN = inputs.matrix-spec-main;
            }
            ''
              cp -r --no-preserve=mode "$src" work
              cd work/internal/spec
              export HOME="$TMPDIR" GOCACHE="$TMPDIR/go-cache" GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0
              go run ./internal/gen
              if ! diff -ru "$src/internal/spec" .; then
                echo "internal/spec is stale: run go generate ./internal/spec in the dev shell" >&2
                exit 1
              fi
              touch "$out"
            '';
        go = pkgs.callPackage ./go-check.nix { inherit (config.packages) crychic-unwrapped; } {
          name = "crychic-go-check";
          nativeBuildInputs = [
            pkgs.golangci-lint
            (pkgs.callPackage ./nilaway.nix { inherit (config.packages) crychic-unwrapped; })
          ];
          checkCommand = ''
            export GOLANGCI_LINT_CACHE="$TMPDIR/golangci-lint-cache"
            go vet -mod=vendor -tags "$GO_TAGS" ./...
            golangci-lint run --config ${../../.golangci.yml} --modules-download-mode=vendor ./...
            GOFLAGS="-mod=vendor -tags=$GO_TAGS" nilaway -test=false -include-pkgs=crychic -exclude-pkgs=crychic/internal/locales ./...
            go test -mod=vendor -tags "$GO_TAGS" ./...
          '';
        };
      }
      // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
        linux-metadata =
          pkgs.runCommand "crychic-linux-metadata-check"
            {
              nativeBuildInputs = [
                pkgs.desktop-file-utils
                pkgs.appstream
              ];
            }
            ''
              desktop-file-validate ${config.packages.crychic-unwrapped.desktopItem}/share/applications/*.desktop
              appstreamcli validate --no-net ${config.packages.crychic-unwrapped.metainfo}/share/metainfo/*.metainfo.xml
              touch $out
            '';
        arch-pkgbuild =
          let
            dummyTarball =
              arch:
              pkgs.runCommand "crychic-dummy-tarball-${arch}" { } ''
                mkdir -p $out
                echo "${arch}" > $out/crychic.tar.gz
              '';
            pkgbuild = config.packages.crychic-pkgbuild.override {
              tarballX86_64 = dummyTarball "x86_64";
              tarballAarch64 = dummyTarball "aarch64";
            };
          in
          pkgs.runCommand "crychic-arch-pkgbuild-check"
            {
              nativeBuildInputs = [ pkgs.pacman ];
            }
            ''
              for dir in ${pkgbuild} ${config.packages.crychic-source-pkgbuild} ${config.packages.crychic-git-pkgbuild}; do
                test -s "$dir/PKGBUILD"
                test -s "$dir/.SRCINFO"
                install -m644 "$dir/PKGBUILD" PKGBUILD
                makepkg --config ${pkgs.pacman}/etc/makepkg.conf \
                  -p PKGBUILD --printsrcinfo | diff -u "$dir/.SRCINFO" -
              done
              touch $out
            '';
      };

      # One per file in vm/scenarios, which may use the node modules in vm/nodes.
      vmTests = pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux (
        let
          mkCrychicVM = pkgs.callPackage ./vm { inherit crychic; };
          nodes = pkgs.lib.mapAttrs' (
            file: _:
            pkgs.lib.nameValuePair (pkgs.lib.removeSuffix ".nix" file) (import (./vm/nodes + "/${file}"))
          ) (builtins.readDir ./vm/nodes);
        in
        pkgs.lib.mapAttrs' (
          file: _:
          let
            name = pkgs.lib.removeSuffix ".nix" file;
          in
          pkgs.lib.nameValuePair name (
            mkCrychicVM ({ inherit name; } // import (./vm/scenarios + "/${file}") { inherit nodes; })
          )
        ) (builtins.readDir ./vm/scenarios)
      );

      apps = {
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
                export MATRIX_SPEC_MAIN=${inputs.matrix-spec-main}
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
          program = pkgs.lib.getExe (pkgs.callPackage ./vm/cli.nix { });
          meta.description = "Run Crychic scenarios in NixOS VMs";
        };
      };

      pre-commit.settings.hooks = {
        treefmt = {
          enable = true;
          package = config.treefmt.build.wrapper;
        };
        nix-flake-check = {
          enable = true;
          name = "nix flake check";
          entry = "nix flake check";
          stages = [ "pre-push" ];
          pass_filenames = false;
          always_run = true;
          formatter = false;
        };
      };

      devShells.default = pkgs.mkShell {
        packages =
          with pkgs;
          [
            go
            gopls
            gotools
            golangci-lint
            pkg-config
            git
            config.treefmt.build.wrapper
          ]
          ++ crychic.runtimeLibs
          ++ config.pre-commit.settings.enabledPackages;

        CGO_ENABLED = "0";
        GOTOOLCHAIN = "auto";
        MATRIX_SPEC = inputs.matrix-spec-target;
        MATRIX_SPEC_MAIN = inputs.matrix-spec-main;
        MATRIX_SPEC_PROPOSALS = inputs.matrix-spec-proposals;

        shellHook = ''
          ${config.pre-commit.installationScript}
        ''
        + pkgs.lib.optionalString pkgs.stdenv.hostPlatform.isLinux ''
          export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath crychic.runtimeLibs}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          export GST_PLUGIN_SYSTEM_PATH_1_0="${
            pkgs.lib.makeSearchPathOutput "lib" "lib/gstreamer-1.0" crychic.gstPlugins
          }''${GST_PLUGIN_SYSTEM_PATH_1_0:+:$GST_PLUGIN_SYSTEM_PATH_1_0}"
          export XDG_DATA_DIRS="${crychic.glycinDataPath}:${crychic.gsettingsPath}''${XDG_DATA_DIRS:+:$XDG_DATA_DIRS}"
        '';
      };
    };
}
