{
  stdenvNoCC,
  jdk21_headless,
  androidenv,
  goModules,
  nsgoModule ? "github.com/nsgo-dev/nsgo",
}:

let
  androidPkgs = androidenv.composeAndroidPackages {
    platformVersions = [ "36" ];
    buildToolsVersions = [ "36.0.0" ];
    includeEmulator = false;
    includeNDK = false;
    includeSystemImages = false;
  };
  platform = builtins.head androidPkgs.platforms;
  buildTools = builtins.head androidPkgs.build-tools;
in
stdenvNoCC.mkDerivation {
  pname = "nsgo-android-runtime";
  version = builtins.substring 0 12 (builtins.hashString "sha256" (toString goModules));

  dontUnpack = true;
  __structuredAttrs = true;

  nativeBuildInputs = [ jdk21_headless ];

  allowedReferences = [ ];

  buildCommand = ''
    cp -r ${goModules}/${nsgoModule}/internal/platform/android android
    chmod -R u+w android

    mkdir -p "$TMPDIR/sdk"
    ln -s "${platform}/libexec/android-sdk/platforms" "$TMPDIR/sdk/platforms"
    ln -s "${buildTools}/libexec/android-sdk/build-tools" "$TMPDIR/sdk/build-tools"
    export ANDROID_HOME="$TMPDIR/sdk"
    sh android/runtime/build.sh

    mkdir -p "$out"
    cp android/runtime/classes.dex android/runtime/classes.jar android/runtime/source.sha256 "$out/"
  '';
}
