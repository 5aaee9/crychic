{
  lib,
  pkgsBuildBuild,
  crychic-unwrapped,
  tarballX86_64,
  tarballAarch64,
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "crychic-pkgbuild";
  inherit (crychic-unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [ pkgsBuildBuild.pacman ];

  buildCommand = ''
    sha256_x86_64=$(sha256sum ${tarballX86_64}/crychic.tar.gz | cut -d' ' -f1)
    sha256_aarch64=$(sha256sum ${tarballAarch64}/crychic.tar.gz | cut -d' ' -f1)
    maintainer=$(sed -n 's/^Maintainer: //p' ${../assets/contrib/debian/control.in})

    mkdir $out
    substitute ${../assets/contrib/arch/PKGBUILD.in} $out/PKGBUILD \
      --subst-var-by maintainer "$maintainer" \
      --subst-var-by upstreamVersion ${finalAttrs.version} \
      --subst-var-by pkgver ${finalAttrs.passthru.pkgver} \
      --subst-var-by description "${crychic-unwrapped.meta.description}" \
      --subst-var-by appID ${crychic-unwrapped.appID} \
      --subst-var-by metainfoID ${crychic-unwrapped.metainfoID} \
      --subst-var-by sha256_x86_64 "$sha256_x86_64" \
      --subst-var-by sha256_aarch64 "$sha256_aarch64"

    (
      cd $out
      makepkg --config ${pkgsBuildBuild.pacman}/etc/makepkg.conf \
        -p PKGBUILD --printsrcinfo > .SRCINFO
    )
  '';

  passthru.pkgver = lib.replaceStrings [ "-" "+" ] [ "_" "_" ] finalAttrs.version;
})
