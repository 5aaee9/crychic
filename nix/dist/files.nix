{
  lib,
  runCommand,
  zstd,
  callPackage,
  distribution,
}:

let
  inherit (distribution.x86_64-linux) unwrapped;
  repositories = callPackage ./repositories.nix { inherit distribution; };
  stable = callPackage ./stable.nix { inherit distribution; };
  filesFor =
    target:
    let
      platform = unwrapped.stdenv.hostPlatform;
      os = if platform.isDarwin then "macos" else platform.parsed.kernel.name;
      arch = if platform.isAarch64 then "arm64" else "x64";
      inherit (target) unwrapped;
      # One thread keeps the compressed portable executable reproducible.
      exeUpdate = runCommand "${unwrapped.releasePrefix}.exe.zst" {
        nativeBuildInputs = [ zstd ];
      } "zstd -19 --single-thread -q ${unwrapped}/bin/crychic.exe -o $out";
    in
    {
      linux = [
        {
          name = "${unwrapped.releasePrefix}.AppImage";
          updateTarget = "${os}_${arch}:appimage";
          path = "${target.appimage}/crychic.AppImage";
        }
        {
          name = "${unwrapped.releasePrefix}.deb";
          updateTarget = "${os}_${arch}:deb";
          path = "${target.deb}/crychic.deb";
        }
        {
          name = "${unwrapped.releasePrefix}.tar.gz";
          path = "${target.tarball}/crychic.tar.gz";
        }
        {
          name = "${unwrapped.releasePrefix}.pkg.tar.gz";
          updateTarget = "${os}_${arch}:pacman";
          path = "${target.pacman}/crychic.pkg.tar.gz";
        }
      ];
      windows = [
        {
          name = "${unwrapped.releasePrefix}-setup.exe";
          updateTarget = "${os}_${arch}:setup";
          path = "${target.setup}/crychic-setup.exe";
        }
        {
          name = "${unwrapped.releasePrefix}.exe";
          path = "${unwrapped}/bin/crychic.exe";
        }
        {
          name = "${unwrapped.releasePrefix}.exe.zst";
          updateTarget = "${os}_${arch}:exe";
          path = exeUpdate;
        }
      ];
      darwin = [
        {
          name = "${unwrapped.releasePrefix}.dmg";
          updateTarget = "${os}_${arch}:dmg";
          path = "${target.dmg}/Crychic.dmg";
        }
      ];
    }
    .${platform.parsed.kernel.name};
  files = lib.concatMap filesFor (lib.attrValues distribution);
in
{
  inherit repositories;
  entries =
    map (item: { inherit (item) name path; }) files
    ++ lib.optionals (unwrapped.versionInfo.channel == "") (
      map
        (name: {
          inherit name;
          path = "${
            if name == "crychic.rb" || lib.hasSuffix ".ebuild" name then stable else repositories
          }/${name}";
        })
        (
          [
            "crychic.json"
            "crychic.rb"
            "crychic-bin-${unwrapped.version}.ebuild"
            "crychic-${unwrapped.version}-x86_64-1.txz"
          ]
          ++ map (arch: "crychic-${unwrapped.version}_1.${arch}.xbps") [
            "x86_64"
            "aarch64"
          ]
        )
    );
  updates = map (item: {
    file = item.name;
    target = item.updateTarget;
  }) (builtins.filter (item: item ? updateTarget) files);
}
