{
  writeShellApplication,
  apksigner,
  coreutils,
  gnused,
  apk,
}:
writeShellApplication {
  name = "sign-android";
  runtimeInputs = [
    apksigner
    coreutils
    gnused
  ];
  runtimeEnv = {
    UNSIGNED_APK = "${apk}/crychic.apk";
    APK_CERTIFICATE = apk.certificate;
    APK_NAME = "${apk.unwrapped.releasePrefix}.apk";
  };
  text = builtins.readFile ../../scripts/release/sign-android;
}
