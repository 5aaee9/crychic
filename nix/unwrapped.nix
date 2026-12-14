{
  lib,
  stdenvNoCC,
  buildGoLatestModule,
  pkgsBuildBuild,
  callPackage,
  libglycin,
  # Release build: no store references, runs outside Nix.
  forDistribution ? false,
  commit ? "",
}:

# CGO is off, so Go cross-compiles without a C toolchain.
(buildGoLatestModule.override {
  stdenv = stdenvNoCC;
  go = pkgsBuildBuild.go_latest;
})
  (finalAttrs: {
    pname = "crychic-unwrapped";
    version = lib.trim (builtins.readFile ../VERSION);

    __structuredAttrs = true;

    src = lib.fileset.toSource {
      root = ../.;
      fileset = lib.fileset.unions [
        ../LICENSE
        ../VERSION
        ../version.go
        ../cmd
        ../internal
        ../go.mod
        ../go.sum
        ../assets/assets.go
        ../assets/icons
        ../assets/logo/crychic.svg
        ../assets/logo/tray
      ];
    };

    vendorHash = "sha256-gZZ+B0aQogPHEzjQH5a3uA/wYr9d72mSWCgvbik7/KQ=";

    subPackages = [ "cmd/crychic" ];
    # Tests cover internal/... and run once in checks.go instead of per target.
    doCheck = false;
    tags = [
      "goolm"
      "sqlite_fts5"
    ];
    # What `nsgo build` links in from cmd/crychic/nsgo.yaml.
    ldflags = [
      "-s"
      "-w"
      "-X github.com/nsgo-dev/nsgo/core.appName=Crychic"
      "-X github.com/nsgo-dev/nsgo/core.appID=${finalAttrs.passthru.appID}"
      "-X github.com/nsgo-dev/nsgo/core.appVersion=${finalAttrs.version}"
      "-X github.com/nsgo-dev/nsgo/core.appBuild=${finalAttrs.version}"
      "-X github.com/nsgo-dev/nsgo/core.appRelease=1"
      "-X github.com/nsgo-dev/nsgo/internal/backend.singleInstance=strict"
    ]
    ++ lib.optionals (commit != "") [ "-X crychic.buildCommit=${commit}" ]
    # Release builds run with the system's glycin, whose version this one is not.
    ++ lib.optionals (!forDistribution && stdenvNoCC.hostPlatform.isLinux) [
      "-X crychic/internal/applog.glycinVersion=${libglycin.version}"
    ]
    ++ lib.optionals stdenvNoCC.hostPlatform.isWindows [ "-H=windowsgui" ];
    env = {
      CGO_ENABLED = "0";
    }
    // lib.optionalAttrs (forDistribution && stdenvNoCC.hostPlatform.isLinux) {
      # nixpkgs' Go defaults to the store's glibc.
      GO_LDSO =
        {
          x86_64-linux = "/lib64/ld-linux-x86-64.so.2";
          aarch64-linux = "/lib/ld-linux-aarch64.so.1";
        }
        .${stdenvNoCC.hostPlatform.system};
    };

    # Not preBuild, which the go-modules derivation also runs.
    postConfigure = ''
      (
        cd cmd/crychic
        export HOME="$TMPDIR"
        export GOCACHE="''${GOCACHE:-$TMPDIR/go-cache}"
        ${lib.getExe finalAttrs.passthru.nsgo} i18n
        # Notices follow the GOOS and GOARCH being built.
        ${lib.getExe finalAttrs.passthru.nsgo} licenses -o "$TMPDIR/THIRD_PARTY_NOTICES.txt" -overlay "$TMPDIR/notices"
      )
      # Links the notices into core.ThirdPartyNotices for the About page.
      export GOFLAGS="$GOFLAGS -overlay=$TMPDIR/notices/overlay.json"
    ''
    + lib.optionalString stdenvNoCC.hostPlatform.isWindows ''
      cp ${finalAttrs.passthru.windowsResources} cmd/crychic/crychic_windows.syso
    '';

    # Build platform tools; the host's would need darwin's cctools.
    nativeBuildInputs = lib.optionals forDistribution (
      [ pkgsBuildBuild.removeReferencesTo ]
      ++ lib.optionals stdenvNoCC.hostPlatform.isDarwin [ pkgsBuildBuild.rcodesign ]
    );

    postInstall = ''
      install -Dm644 "$TMPDIR/THIRD_PARTY_NOTICES.txt" "$out/share/licenses/crychic/THIRD_PARTY_NOTICES.txt"
    '';

    postFixup = lib.optionalString forDistribution (
      ''
        for bin in $out/bin/*; do
          for ref in $(grep -aoE "$NIX_STORE/[a-z0-9]{32}-" "$bin" | sort -u); do
            remove-references-to -t "$ref" "$bin"
          done
        done
      ''
      + lib.optionalString stdenvNoCC.hostPlatform.isDarwin ''
        # Rewriting the paths broke the ad-hoc signature.
        for bin in $out/bin/*; do
          rcodesign sign --binary-identifier ${finalAttrs.passthru.appID} "$bin"
        done
      ''
    );

    allowedReferences = if forDistribution then [ ] else null;

    passthru = {
      appID = "crychic.moe";

      # The pinned nsgo for the build platform. It depends only on the vendored
      # modules, so every target and source change reuses one build.
      nsgo = pkgsBuildBuild.stdenvNoCC.mkDerivation {
        name = "nsgo";
        nativeBuildInputs = [ pkgsBuildBuild.go_latest ];
        buildCommand = ''
          mkdir src && cd src
          cp ${../go.mod} go.mod
          cp ${../go.sum} go.sum
          cp -r ${finalAttrs.goModules} vendor
          HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache CGO_ENABLED=0 \
            go build -mod=vendor -trimpath -o $out/bin/nsgo github.com/nsgo-dev/nsgo/cmd/nsgo
        '';
        meta.mainProgram = "nsgo";
      };

      metainfoID = "moe.crychic.crychic";

      desktopItem =
        pkgsBuildBuild.runCommand "${finalAttrs.passthru.appID}.desktop"
          {
            file = pkgsBuildBuild.replaceVars ../assets/contrib/linux/crychic.moe.desktop.in {
              inherit (finalAttrs.passthru) appID;
              description = finalAttrs.meta.description;
            };
          }
          ''
            install -Dm644 "$file" "$out/share/applications/${finalAttrs.passthru.appID}.desktop"
          '';

      metainfo =
        pkgsBuildBuild.runCommand "${finalAttrs.passthru.metainfoID}.metainfo.xml"
          {
            file = pkgsBuildBuild.replaceVars ../assets/contrib/linux/moe.crychic.crychic.metainfo.xml.in {
              inherit (finalAttrs.passthru) appID metainfoID;
              description = finalAttrs.meta.description;
            };
          }
          ''
            install -Dm644 "$file" "$out/share/metainfo/${finalAttrs.passthru.metainfoID}.metainfo.xml"
          '';

      # Icon and version resources for go build to link in.
      windowsResources =
        pkgsBuildBuild.runCommand "crychic-windows-resources"
          {
            nativeBuildInputs = with pkgsBuildBuild; [
              librsvg
              icoutils
              llvm
            ];
            rc = pkgsBuildBuild.replaceVars ../assets/contrib/windows/crychic.rc.in {
              inherit (finalAttrs) version;
              versionParts = lib.concatStringsSep "," (
                lib.take 4 (lib.splitVersion finalAttrs.version ++ lib.replicate 4 "0")
              );
            };
          }
          ''
            # nsgo's icon sizes; Windows takes PNG only at 256.
            for size in 16 20 24 32 40 48 64 256; do
              rsvg-convert -w $size -h $size ${../assets/logo/windows/crychic.svg} -o icon-$size.png
            done
            icotool -c -o crychic.ico icon-{16,20,24,32,40,48,64}.png -r icon-256.png
            llvm-windres --no-preprocess --target=${stdenvNoCC.hostPlatform.config} \
              -O coff "$rc" $out
          '';

      appleTranslate =
        if stdenvNoCC.buildPlatform.isDarwin && stdenvNoCC.hostPlatform.isDarwin then
          callPackage ./apple-translate.nix { inherit forDistribution; }
        else
          null;
      app = callPackage ./macos-app.nix {
        crychic-unwrapped = finalAttrs.finalPackage;
        apple-translate = finalAttrs.passthru.appleTranslate;
      };
      dmg = callPackage ./macos-dmg.nix { crychic-app = finalAttrs.passthru.app; };
      deb = callPackage ./debian-package.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      tarball = callPackage ./linux-tarball.nix { crychic-unwrapped = finalAttrs.finalPackage; };

      releasePrefix = "crychic-${finalAttrs.version}-${stdenvNoCC.hostPlatform.parsed.kernel.name}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";

      # This platform's release files, as linkFarm entries.
      releases =
        {
          linux = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.deb";
              path = "${finalAttrs.passthru.deb}/crychic.deb";
            }
            {
              name = "${finalAttrs.passthru.releasePrefix}.tar.gz";
              path = "${finalAttrs.passthru.tarball}/crychic.tar.gz";
            }
          ];
          windows = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.exe";
              path = "${finalAttrs.finalPackage}/bin/crychic.exe";
            }
          ];
          darwin = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.dmg";
              path = "${finalAttrs.passthru.dmg}/Crychic.dmg";
            }
          ];
        }
        .${stdenvNoCC.hostPlatform.parsed.kernel.name};
    };

    meta = {
      description = "Crychic Matrix client";
      license = lib.licenses.agpl3Plus;
      mainProgram = "crychic";
      platforms = lib.platforms.linux ++ lib.platforms.darwin ++ lib.platforms.windows;
    };
  })
