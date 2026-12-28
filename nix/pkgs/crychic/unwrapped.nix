{
  lib,
  stdenv,
  stdenvNoCC,
  buildGoLatestModule,
  pkgsBuildBuild,
  rcodesign,
  libglycin,
  # Release build: no store references, runs outside Nix.
  forDistribution ? false,
  # The flake's Git metadata: lastModifiedDate, shortRev, dirtyShortRev.
  sourceInfo ? { },
}:

let
  inherit (stdenvNoCC.hostPlatform) isAndroid isiOS;
  # nixpkgs counts Android as Linux.
  isLinux = stdenvNoCC.hostPlatform.isLinux && !isAndroid;

  moduleFiles = lib.fileset.unions [
    ../../../LICENSE
    ../../../VERSION
    ../../../version.go
    ../../../cmd
    ../../../internal
    ../../../go.mod
    ../../../go.sum
    (lib.fileset.difference ../../../assets ../../../assets/contrib)
  ];

  # The Go module with its tests, for the vendored modules and the checks.
  moduleSrc = lib.fileset.toSource {
    root = ../../..;
    fileset = moduleFiles;
  };

  # Only Android and iOS use cgo: purego's loader on Android, and Go links iOS
  # only externally. The other targets cross-compile without a C toolchain.
  buildGoModule = buildGoLatestModule.override (
    {
      stdenv = if isAndroid then stdenv else stdenvNoCC;
    }
    # The build platform's Go takes the NDK's clang from CC, so no Go toolchain is built for Android.
    // lib.optionalAttrs isAndroid { go = pkgsBuildBuild.go_latest; }
  );

  # On iOS, clang and ld64.lld link against Xcode's SDK, which nsgo licenses
  # also finds them by, on PATH and in SDKROOT.
  iosSDKROOT = "${pkgsBuildBuild.iphoneos-sdk}/${pkgsBuildBuild.iphoneos-sdk.sdkName}";
  iosCC = lib.concatStringsSep " " [
    "clang"
    "-target ${stdenvNoCC.hostPlatform.config}${stdenvNoCC.hostPlatform.darwinMinVersion}"
    "-isysroot ${iosSDKROOT}"
    "-fuse-ld=lld"
    # The linker named is unused where clang only compiles, and runtime/cgo's
    # -Werror makes that warning an error.
    "-Qunused-arguments"
  ];

  # The NDK behind stdenv's clang, where nsgo looks up build.cgo's compiler.
  androidNDK =
    (pkgsBuildBuild.androidenv.composeAndroidPackages {
      includeNDK = true;
      # stdenv.cc.version is the bundled Clang's; the unwrapped bintools carry the NDK's.
      ndkVersion = stdenv.cc.bintools.bintools.version;
    }).ndk-bundle;
in
buildGoModule (finalAttrs: {
  pname = "crychic-unwrapped";
  inherit (finalAttrs.passthru.versionInfo) version;

  __structuredAttrs = true;

  # Test-only changes leave the package and its derivation untouched.
  src = lib.fileset.toSource {
    root = ../../..;
    fileset = lib.fileset.difference moduleFiles (
      lib.fileset.fileFilter (file: lib.hasSuffix "_test.go" file.name) ../../..
    );
  };

  vendorHash = null;

  subPackages = [ "cmd/crychic" ];
  # Tests cover internal/... and run once in checks.go-test-* instead of per target.
  doCheck = false;
  tags = [
    "goolm"
    "sqlite_fts5"
  ]
  # Resolves names through the device's DNS servers; `nsgo build` adds it itself.
  ++ lib.optionals isAndroid [ "nsgo_android_dns" ];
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
  ++ lib.optionals (!forDistribution && isLinux) [
    "-X crychic/internal/applog.glycinVersion=${libglycin.version}"
  ]
  ++ lib.optionals stdenvNoCC.hostPlatform.isWindows [ "-H=windowsgui" ];
  env = {
    CGO_ENABLED = if isAndroid || isiOS then "1" else "0";
  }
  // lib.optionalAttrs isiOS {
    CC = iosCC;
    SDKROOT = iosSDKROOT;
  }
  // lib.optionalAttrs (!isAndroid && !isiOS) {
    # nixpkgs' cross Go links externally by default, which needs a C toolchain.
    GO_EXTLINK_ENABLED = "0";
  }
  // lib.optionalAttrs (forDistribution && isLinux) {
    # nixpkgs' Go defaults to the store's glibc.
    GO_LDSO =
      {
        x86_64-linux = "/lib64/ld-linux-x86-64.so.2";
        aarch64-linux = "/lib/ld-linux-aarch64.so.1";
      }
      .${stdenvNoCC.hostPlatform.system};
  };

  postConfigure =
    lib.optionalString isAndroid ''
      export GOOS=android # nixpkgs sets linux
      export ANDROID_NDK_HOME=${androidNDK}/libexec/android-sdk/ndk-bundle
    ''
    + ''
      cp -r --reflink=auto ${finalAttrs.passthru.goModules} vendor
      (
        cd cmd/crychic
        export HOME="$TMPDIR"
        export GOCACHE="''${GOCACHE:-$TMPDIR/go-cache}"
        ${lib.getExe finalAttrs.passthru.nsgo} i18n
        # Go vendoring omits the SQLCipher license under engine/. Include it
        # in both the distributed notices and the embedded About page.
        sqliteNotice=../../vendor/github.com/liustack/sqlite/NOTICE.md
        chmod u+w "$sqliteNotice"
        printf "\nSQLCipher\n\n" >> "$sqliteNotice"
        cat ${./SQLCIPHER-LICENSE} >> "$sqliteNotice"
        # Notices follow the GOOS and GOARCH being built.
        ${lib.getExe finalAttrs.passthru.nsgo} licenses ${lib.optionalString isAndroid "-target android_arm64"}${lib.optionalString isiOS "-target ios"} -o "$TMPDIR/THIRD_PARTY_NOTICES.txt" -overlay "$TMPDIR/notices"
      )
      # Links the notices into core.ThirdPartyNotices for the About page.
      export GOFLAGS="$GOFLAGS -overlay=$TMPDIR/notices/overlay.json"
    ''
    + lib.optionalString stdenvNoCC.hostPlatform.isWindows ''
      cp ${finalAttrs.passthru.windowsResources} cmd/crychic/crychic_windows.syso
    '';

  # Not spliced: nukeReferences for a darwin target needs darwin's cctools.
  nativeBuildInputs =
    lib.optionals isiOS [
      pkgsBuildBuild.llvmPackages.clang-unwrapped
      pkgsBuildBuild.llvmPackages.lld
    ]
    ++ lib.optionals forDistribution (
      [ pkgsBuildBuild.nukeReferences ] ++ lib.optionals stdenvNoCC.hostPlatform.isDarwin [ rcodesign ]
    );

  postInstall = ''
    install -Dm644 "$TMPDIR/THIRD_PARTY_NOTICES.txt" "$out/share/licenses/crychic/THIRD_PARTY_NOTICES.txt"
  '';

  postFixup = lib.optionalString forDistribution (
    ''
      nuke-refs $out/bin/*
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
    versionInfo = import ../../lib/version.nix {
      version = lib.trim (builtins.readFile ../../../VERSION);
      lastModifiedDate = sourceInfo.lastModifiedDate or null;
      shortRev = sourceInfo.shortRev or null;
    };

    # Built for the build platform, so every target shares one fetch.
    # `go mod vendor` also vendors test-only dependencies, so it needs the tests.
    goModules = pkgsBuildBuild.callPackage ./go-modules.nix { src = moduleSrc; };

    inherit moduleSrc;

    # The pinned nsgo for the build platform. It depends only on the vendored
    # modules, so every target and source change reuses one build.
    nsgo = pkgsBuildBuild.callPackage ../nsgo/package.nix {
      inherit (finalAttrs.passthru) goModules;
    };

    metainfoID = "moe.crychic.crychic";

    windowsResources = pkgsBuildBuild.callPackage ./windows.nix {
      inherit (finalAttrs.passthru) versionInfo;
      target = stdenvNoCC.hostPlatform.config;
    };

    appID = "crychic.moe";

    inherit (finalAttrs.passthru.linuxFiles finalAttrs.passthru.appID) desktopItem metainfo;

    linuxFiles = pkgsBuildBuild.callPackage ./linux.nix {
      unwrapped = finalAttrs.finalPackage;
    };

    # What `nsgo package` reads.
    nsgoConfig = lib.fileset.toSource {
      root = ../../..;
      fileset = lib.fileset.unions [
        ../../../cmd/crychic/nsgo.yaml
        ../../../assets
        ../../../internal/locales
      ];
    };

    os = if isAndroid then "android" else stdenvNoCC.hostPlatform.parsed.kernel.name;

    releasePrefix = "crychic-${finalAttrs.version}-${finalAttrs.passthru.os}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";
  };

  meta = {
    description = "Crychic Matrix client";
    license = lib.licenses.agpl3Plus;
    mainProgram = "crychic";
    platforms = lib.platforms.linux ++ lib.platforms.darwin ++ lib.platforms.windows;
  };
})
