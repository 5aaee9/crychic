# Backports NixOS/nixpkgs f031edb731b6 and c91d8c244c8e, which nixos-unstable
# lacks: NDK r30 headers reject clang's unversioned target ("Unversioned target
# triples are not supported!"), and a versioned target defines __ANDROID_API__.
final: prev:
let
  api = prev.stdenv.targetPlatform.androidSdkVersion;
  from = [
    ''echo "-D__ANDROID_API__=${api}" >> $out/nix-support/cc-cflags''
    "-target aarch64-linux-android "
  ];
  to = [
    ""
    "-target aarch64-linux-android${api} "
  ];
in
{
  androidndkPkgs_30 = prev.androidndkPkgs_30 // {
    clang = prev.androidndkPkgs_30.clang.override (old: {
      extraBuildCommands =
        assert final.lib.all (s: final.lib.hasInfix s old.extraBuildCommands) from;
        builtins.replaceStrings from to old.extraBuildCommands
        # cc-wrapper's own define, which it adds before these commands run.
        + ''
          substituteInPlace $out/nix-support/cc-cflags --replace-fail "-D__ANDROID_API__=${api} " ""
        '';
    });
  };
}
