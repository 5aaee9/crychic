{
  lib,
  stdenvNoCC,
  crychic-unwrapped,
  android-runtime,
  pname ? "crychic-apk",
  appID ? "moe.crychic.app",
}:

let
  nsgo = crychic-unwrapped.nsgo.override { androidRuntime = android-runtime; };
in
# Unsigned: the signing key never enters a derivation.
stdenvNoCC.mkDerivation (finalAttrs: {
  inherit pname;
  inherit (finalAttrs.passthru.unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [ nsgo ];

  allowedReferences = [ ];

  buildCommand = ''
    mkdir -p payload "$out"
    ln -s ${lib.getExe finalAttrs.passthru.unwrapped} payload/crychic
    ln -s ${finalAttrs.passthru.unwrapped}/share/licenses/crychic/THIRD_PARTY_NOTICES.txt payload/

    export HOME="$TMPDIR"
    nsgo package \
      -target android_arm64 \
      -id ${finalAttrs.passthru.appID} \
      -from payload \
      -exe crychic \
      -version ${finalAttrs.version} \
      -build-number ${toString finalAttrs.passthru.unwrapped.versionInfo.versionCode} \
      -o "$out/crychic.apk" \
      ${finalAttrs.passthru.unwrapped.nsgoConfig}/cmd/crychic
  '';

  passthru = {
    unwrapped = crychic-unwrapped;
    inherit appID;
    # SHA-256 of the certificate every release is signed with.
    certificate = "1cac13071b543bc49337f9bef33c997544811b71e34f4664431d477ca4c0bb44";
  };
})
