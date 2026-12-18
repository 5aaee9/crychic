{
  lib,
  stdenvNoCC,
  buildGoLatestModule,
  pkgsBuildBuild,
  callPackage,
  libglycin,
  # Release build: no store references, runs outside Nix.
  forDistribution ? false,
  # The flake's Git metadata: lastModifiedDate, shortRev, dirtyShortRev.
  sourceInfo ? { },
}:

# CGO is off, so Go cross-compiles without a C toolchain.
(buildGoLatestModule.override {
  stdenv = stdenvNoCC;
  go = pkgsBuildBuild.go_latest;
})
  (finalAttrs: {
    pname = "crychic-unwrapped";
    inherit (finalAttrs.passthru.versionInfo) version;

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
        ../assets/schemes/example.crychic_theme.yaml
      ];
    };

    vendorHash = "sha256-0G/uiGWyYG5t++r+edEU+AIXSo7i/2Jy4WsiVgCZjIE=";
    # Named after go.sum, not the version, which changes every commit: a changed
    # go.sum refetches and fails on a stale vendorHash instead of reusing old modules.
    overrideModAttrs = _: {
      name = "crychic-go-modules-${builtins.substring 0 12 (builtins.hashFile "sha256" ../go.sum)}";
    };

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
      "-X github.com/nsgo-dev/nsgo/core.appBuild=${finalAttrs.passthru.versionInfo.buildNumber}"
      "-X github.com/nsgo-dev/nsgo/core.appRelease=1"
      "-X crychic.buildVersion=${finalAttrs.version}"
      "-X github.com/nsgo-dev/nsgo/internal/backend.singleInstance=strict"
    ]
    # Only builds of a clean commit update themselves.
    ++ lib.optionals (!finalAttrs.passthru.versionInfo.development) [
      "-X crychic.buildChannel=${
        if finalAttrs.passthru.versionInfo.channel == "" then
          "release"
        else
          finalAttrs.passthru.versionInfo.channel
      }"
    ]
    ++ lib.optionals (sourceInfo ? shortRev || sourceInfo ? dirtyShortRev) [
      "-X crychic.buildCommit=${sourceInfo.shortRev or sourceInfo.dirtyShortRev}"
    ]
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
      versionInfo = import ./version.nix {
        version = lib.trim (builtins.readFile ../VERSION);
        lastModifiedDate = sourceInfo.lastModifiedDate or null;
        shortRev = sourceInfo.shortRev or null;
      };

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

      # Dependencies of the Arch packages: the AUR PKGBUILDs and the direct package.
      archDependencies = {
        depends = [
          "cairo"
          "fontconfig"
          "glib2"
          "gtk4>=4.14"
          "hicolor-icon-theme"
          "libepoxy"
          "libglvnd"
          "pango"
        ];

        optdepends = [
          "alsa-lib: audio output"
          "glycin: sandboxed image decoding"
          "gst-libav: H.264 and AAC video decoding"
          "gst-plugins-bad: GstPlay video playback backend"
          "gst-plugins-base: core video playback plugins"
          "gst-plugins-good: common media demuxers and decoders"
          "gstreamer: video playback and notification sounds"
          "icu: select Chinese and Japanese text word by word"
          "org.freedesktop.secrets: store login credentials in the system keyring"
          "xdg-desktop-portal: native file chooser and system settings integration"
        ];
      };

      windowsIcon =
        pkgsBuildBuild.runCommand "crychic.ico"
          {
            nativeBuildInputs = with pkgsBuildBuild; [
              librsvg
              icoutils
            ];
          }
          ''
            # nsgo's icon sizes; Windows takes PNG only at 256.
            for size in 16 20 24 32 40 48 64 256; do
              rsvg-convert -w $size -h $size ${../assets/logo/windows/crychic.svg} -o icon-$size.png
            done
            icotool -c -o $out icon-{16,20,24,32,40,48,64}.png -r icon-256.png
          '';

      # Icon and version resources for go build to link in.
      windowsResources =
        pkgsBuildBuild.runCommand "crychic-windows-resources"
          {
            nativeBuildInputs = [ pkgsBuildBuild.llvm ];
            rc = pkgsBuildBuild.replaceVars ../assets/contrib/windows/crychic.rc.in {
              inherit (finalAttrs) version;
              versionParts = finalAttrs.passthru.versionInfo.windowsVersion;
            };
          }
          ''
            ln -s ${finalAttrs.passthru.windowsIcon} crychic.ico
            llvm-windres --no-preprocess --target=${stdenvNoCC.hostPlatform.config} \
              -O coff "$rc" $out
          '';

      app = callPackage ./macos-app.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      dmg = callPackage ./macos-dmg.nix { crychic-app = finalAttrs.passthru.app; };
      deb = callPackage ./debian-package.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      appimage = pkgsBuildBuild.callPackage ./appimage.nix { unwrapped = finalAttrs.finalPackage; };
      tarball = callPackage ./linux-tarball.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      pacman = callPackage ./arch-package.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      setup = callPackage ./windows-installer.nix { crychic-unwrapped = finalAttrs.finalPackage; };

      appID = "crychic.moe";

      inherit (finalAttrs.passthru.linuxFiles finalAttrs.passthru.appID) desktopItem metainfo;

      linuxFiles = appID: rec {
        desktopItem =
          pkgsBuildBuild.runCommand "${appID}.desktop"
            {
              file = pkgsBuildBuild.replaceVars ../assets/contrib/linux/crychic.moe.desktop.in {
                inherit appID;
                description = finalAttrs.meta.description;
              };
            }
            ''
              install -Dm644 "$file" "$out/share/applications/${appID}.desktop"
            '';

        metainfo =
          pkgsBuildBuild.runCommand "${finalAttrs.passthru.metainfoID}.metainfo.xml"
            {
              file = pkgsBuildBuild.replaceVars ../assets/contrib/linux/moe.crychic.crychic.metainfo.xml.in {
                inherit appID;
                inherit (finalAttrs.passthru) metainfoID;
                description = finalAttrs.meta.description;
              };
            }
            ''
              install -Dm644 "$file" "$out/share/metainfo/${finalAttrs.passthru.metainfoID}.metainfo.xml"
            '';

        install = ''
          install -Dm755 ${lib.getExe finalAttrs.finalPackage} "$root/bin/crychic"
          install -Dm644 -t "$root/share/applications" \
            ${desktopItem}/share/applications/*.desktop
          install -Dm644 -t "$root/share/metainfo" \
            ${metainfo}/share/metainfo/*.metainfo.xml
          install -Dm644 ${../assets/logo/linux/hicolor/scalable/apps/crychic.svg} \
            "$root/share/icons/hicolor/scalable/apps/${appID}.svg"
          install -Dm644 ${../assets/logo/linux/hicolor/symbolic/apps/crychic-symbolic.svg} \
            "$root/share/icons/hicolor/symbolic/apps/${appID}-symbolic.svg"
          install -Dm644 ${../LICENSE} "$root/share/licenses/crychic/LICENSE"
          install -Dm644 ${finalAttrs.finalPackage}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt \
            "$root/share/licenses/crychic/THIRD_PARTY_NOTICES.txt"
        '';
      };

      releasePrefix = "crychic-${finalAttrs.version}-${stdenvNoCC.hostPlatform.parsed.kernel.name}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";

      # The updater downloads the portable executable compressed. A single
      # thread keeps the output the same on every builder.
      exeUpdate = pkgsBuildBuild.runCommand "${finalAttrs.passthru.releasePrefix}.exe.zst" {
        nativeBuildInputs = [ pkgsBuildBuild.zstd ];
      } "zstd -19 --single-thread -q ${finalAttrs.finalPackage}/bin/crychic.exe -o $out";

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
            {
              name = "${finalAttrs.passthru.releasePrefix}.pkg.tar.gz";
              path = "${finalAttrs.passthru.pacman}/crychic.pkg.tar.gz";
            }
          ];
          windows = [
            {
              name = "${finalAttrs.passthru.releasePrefix}-setup.exe";
              path = "${finalAttrs.passthru.setup}/crychic-setup.exe";
            }
            {
              name = "${finalAttrs.passthru.releasePrefix}.exe";
              path = "${finalAttrs.finalPackage}/bin/crychic.exe";
            }
            {
              name = "${finalAttrs.passthru.releasePrefix}.exe.zst";
              path = finalAttrs.passthru.exeUpdate;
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
