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
  text = ''
    if [[ $# != 1 ]]; then
      echo 'usage: sign-android ASSETS' >&2
      exit 2
    fi
    : "''${ANDROID_KEYSTORE:?}" "''${ANDROID_KEYSTORE_PASSWORD:?}"
    assets=$(realpath -e -- "$1")
    umask 077
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    base64 -d <<<"$ANDROID_KEYSTORE" >"$work/keystore.p12"

    apksigner sign --ks "$work/keystore.p12" --ks-type PKCS12 --ks-key-alias crychic \
      --ks-pass env:ANDROID_KEYSTORE_PASSWORD --alignment-preserved true --v4-signing-enabled false \
      --out "$work/signed.apk" ${apk}/crychic.apk

    # Android refuses an update signed with another key, so never publish one.
    signer=$(apksigner verify --print-certs "$work/signed.apk" |
      sed -n 's/^.*certificate SHA-256 digest: //p' | sort -u)
    if [[ $signer != 1cac13071b543bc49337f9bef33c997544811b71e34f4664431d477ca4c0bb44 ]]; then
      echo "Signed with an unexpected certificate: $signer" >&2
      exit 1
    fi
    install -m644 -- "$work/signed.apk" "$assets/${apk.unwrapped.releasePrefix}.apk"
  '';
}
