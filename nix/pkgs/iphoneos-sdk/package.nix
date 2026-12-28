{
  requireFile,
  runCommand,
}:

# Apple's iPhoneOS SDK from Xcode, which no public source serves. It comes
# from the crychic Attic cache, or from a Mac with this Xcode.
let
  version = "27.3";
  name = "iPhoneOS${version}.sdk";
  sdk = requireFile {
    inherit name;
    hashMode = "recursive";
    hash = "sha256-6eioWSoO/bBtFWxFIX+GMzb3KQdH3zBaH+yddxRMq/k=";
    message = ''
      ${name} comes from the crychic Attic cache. Without access to it, add
      it from a Mac with Xcode ${version} (27C47):

        ditto "$(xcrun --sdk iphoneos --show-sdk-path)" /tmp/${name}
        nix-store --add-fixed --recursive sha256 /tmp/${name}

      and copy that store path here with nix copy.
    '';
  };
in
# clang tells an SDK's platform from its directory's name, which in the
# store starts with a hash.
runCommand "iphoneos-sdk-${version}"
  {
    passthru = {
      inherit version sdk;
      sdkName = name;
    };
  }
  ''
    mkdir $out
    ln -s ${sdk} $out/${name}
  ''
