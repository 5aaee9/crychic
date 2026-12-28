{
  pkgs,
  nativePackages,
}:

let
  # The Android SDK and NDK packages the builds use, and no other unfree package.
  androidConfig = {
    android_sdk.accept_license = true;
    allowUnfreePredicate =
      p:
      builtins.elem (pkgs.lib.getName p) [
        "aarch64-unknown-linux-android-ndk-toolchain"
        "aarch64-unknown-linux-android-ndk-toolchain-wrapper"
        "android-sdk-build-tools"
        "android-sdk-ndk"
        "android-sdk-platform-tools"
        "android-sdk-platforms"
        "android-sdk-tools"
        "build-tools"
        "ndk"
        "platform-tools"
        "platforms"
        "tools"
      ];
  };
  androidSdkPkgs = import pkgs.path {
    localSystem = { inherit (pkgs.stdenv.buildPlatform) system; };
    config = androidConfig;
  };
in
pkgs.lib.mapAttrs
  (
    system: target:
    let
      unwrapped = target.crychic-unwrapped.override { forDistribution = true; };
      callTarget = target.newScope {
        crychic-unwrapped = unwrapped;
        portableFFmpeg = target.callPackage ./linux/ffmpeg.nix { };
        portableTinyASR = target.callPackage ./linux/tinyasr.nix { };
      };
    in
    {
      inherit unwrapped;
    }
    // {
      darwin = rec {
        app = callTarget ./darwin/app.nix { };
        dmg = callTarget ./darwin/dmg.nix { crychic-app = app; };
      };
      linux = rec {
        flatpak = callTarget ./linux/flatpak.nix { };
        appimage = callTarget ./linux/appimage.nix {
          # Native GTK and GStreamer come from the binary cache; cross builds do not.
          inherit (nativePackages.${system}) crychic;
        };
        deb = callTarget ./linux/deb.nix { };
        rpm = callTarget ./linux/rpm.nix { inherit deb; };
        tarball = callTarget ./linux/tarball.nix { };
        pacman = callTarget ./linux/pacman.nix { inherit tarball; };
      };
      windows.setup = callTarget ./windows/installer.nix { };
      ios.ipa = callTarget ./ios/ipa.nix { };
      android =
        let
          android-runtime = androidSdkPkgs.callPackage ./android/runtime.nix {
            inherit (unwrapped) goModules;
          };
        in
        {
          apk = callTarget ./android/apk.nix { inherit android-runtime; };
          apk-debug = callTarget ./android/apk.nix {
            inherit android-runtime;
            pname = "crychic-apk-debug";
            appID = "moe.crychic.debugapp";
          };
        };
    }
    .${unwrapped.os}
  )
  (
    {
      x86_64-linux = pkgs.pkgsCross.gnu64;
      aarch64-linux = pkgs.pkgsCross.aarch64-multiplatform;
      inherit (pkgs.pkgsCross) x86_64-windows aarch64-windows;
      aarch64-darwin = import pkgs.path {
        localSystem = { inherit (pkgs.stdenv.buildPlatform) system; };
        crossSystem = pkgs.lib.systems.examples.aarch64-darwin // {
          # The oldest macOS the app runs on, its LSMinimumSystemVersion.
          darwinMinVersion = "13.0";
        };
        inherit (pkgs) config overlays;
      };
      # The NDK links Android's cgo build.
      aarch64-android = import pkgs.path {
        localSystem = { inherit (pkgs.stdenv.buildPlatform) system; };
        crossSystem = pkgs.lib.systems.examples.aarch64-android-prebuilt // {
          # android.min_sdk in cmd/crychic/nsgo.yaml.
          androidSdkVersion = "29";
        };
        config = androidConfig;
        inherit (pkgs) overlays;
      };
    }
    # nsgo builds for iOS with Xcode on a Mac, which the sandbox does not have.
    // pkgs.lib.optionalAttrs pkgs.stdenv.buildPlatform.isLinux {
      aarch64-ios = import pkgs.path {
        localSystem = { inherit (pkgs.stdenv.buildPlatform) system; };
        crossSystem = {
          config = "aarch64-apple-ios";
          # The oldest iOS the app runs on, nsgo's default MinimumOSVersion.
          darwinMinVersion = "15.0";
          darwinSdkVersion = pkgs.iphoneos-sdk.version;
        };
        config = pkgs.config // {
          # The iPhoneOS SDK, and no other unfree package.
          allowUnfreePredicate = p: pkgs.lib.getName p == pkgs.iphoneos-sdk.sdkName;
        };
        inherit (pkgs) overlays;
      };
    }
  )
