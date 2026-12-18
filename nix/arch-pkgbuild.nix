{
  lib,
  pkgsBuildBuild,
  crychic-unwrapped,
  tarballX86_64 ? null,
  tarballAarch64 ? null,
  variant ? "bin",
}:

pkgsBuildBuild.stdenvNoCC.mkDerivation (finalAttrs: {
  inherit (finalAttrs.passthru.current) pname;
  inherit (crychic-unwrapped) version;

  __structuredAttrs = true;

  nativeBuildInputs = [ pkgsBuildBuild.pacman ];

  buildCommand = ''
    maintainer=$(sed -n 's/^Maintainer: //p' ${../assets/contrib/debian/control.in})
    ${finalAttrs.passthru.current.extraVars}

    mkdir $out
    substitute ${finalAttrs.passthru.current.template} $out/PKGBUILD \
      --subst-var-by maintainer "$maintainer" \
      --subst-var-by description "${crychic-unwrapped.meta.description}" \
      --subst-var-by appID ${crychic-unwrapped.appID} \
      --subst-var-by metainfoID ${crychic-unwrapped.metainfoID} \
      --subst-var-by depends "${finalAttrs.passthru.dependsBlock}" \
      --subst-var-by optdepends "${finalAttrs.passthru.optdependsBlock}" \
      ${finalAttrs.passthru.current.extraSubs}

    sed -i '/^@EMPTY_LINE@$/d' $out/PKGBUILD
    awk 'NF || !blank { print } { blank = !NF }' $out/PKGBUILD > $out/PKGBUILD.tmp
    mv $out/PKGBUILD.tmp $out/PKGBUILD

    (
      cd $out
      makepkg --config ${pkgsBuildBuild.pacman}/etc/makepkg.conf \
        -p PKGBUILD --printsrcinfo > .SRCINFO
    )
  '';

  passthru = {
    pkgver = crychic-unwrapped.versionInfo.archVersion;

    depends = [
      "cairo"
      "fontconfig"
      "glib2"
      "gtk4>=4.14"
      "hicolor-icon-theme"
      "libepoxy"
      "libglvnd"
      "pango"
    ];

    optdepends = [
      "alsa-lib: audio output"
      "glycin: sandboxed image decoding"
      "gst-libav: H.264 and AAC video decoding"
      "gst-plugins-bad: GstPlay video playback backend"
      "gst-plugins-base: core video playback plugins"
      "gst-plugins-good: common media demuxers and decoders"
      "gstreamer: video playback and notification sounds"
      "icu: select Chinese and Japanese text word by word"
      "org.freedesktop.secrets: store login credentials in the system keyring"
      "xdg-desktop-portal: native file chooser and system settings integration"
    ];

    formatArrayItems = items: lib.concatMapStringsSep "\n" (item: "  '${item}'") items;
    dependsBlock = finalAttrs.passthru.formatArrayItems finalAttrs.passthru.depends;
    optdependsBlock = finalAttrs.passthru.formatArrayItems finalAttrs.passthru.optdepends;

    gitPkgverFunc = ''
      pkgver() {
        cd crychic
        if git describe --long --tags --abbrev=7 --match 'v*' >/dev/null 2>&1; then
          git describe --long --tags --abbrev=7 --match 'v*' | sed 's/^v//;s/\([^-]*-g\)/r\1/;s/-/./g'
        else
          # main's VERSION is canary; epoch 1 keeps 0.rN above the 0.1.0.rN builds before it.
          printf '0.r%s.g%s' "$(git rev-list --count HEAD)" "$(git rev-parse --short=7 HEAD)"
        fi
      }
    '';

    variants = {
      bin = {
        pname = "crychic-pkgbuild";
        template = ../assets/contrib/arch/PKGBUILD.in;
        extraVars = ''
          sha256_x86_64=$(sha256sum ${tarballX86_64}/crychic.tar.gz | cut -d' ' -f1)
          sha256_aarch64=$(sha256sum ${tarballAarch64}/crychic.tar.gz | cut -d' ' -f1)
        '';
        extraSubs = ''
          --subst-var-by upstreamVersion ${finalAttrs.version} \
          --subst-var-by pkgver ${finalAttrs.passthru.pkgver} \
          --subst-var-by sha256_x86_64 "$sha256_x86_64" \
          --subst-var-by sha256_aarch64 "$sha256_aarch64"
        '';
      };
      source = {
        pname = "crychic-source-pkgbuild";
        template = ../assets/contrib/arch/PKGBUILD.source.in;
        extraVars = "";
        extraSubs = ''
          --subst-var-by pkgverHeader ${lib.escapeShellArg "pkgname=crychic-src
_pkgver=${finalAttrs.version}
pkgver=${finalAttrs.passthru.pkgver}"} \
          --subst-var-by providesConflicts ${lib.escapeShellArg "provides=('crychic')
conflicts=('crychic')"} \
          --subst-var-by source 'git+$url.git#tag=v$_pkgver' \
          --subst-var-by pkgverFunc ""
        '';
      };
      git = {
        pname = "crychic-git-pkgbuild";
        template = ../assets/contrib/arch/PKGBUILD.source.in;
        extraVars = "";
        extraSubs = ''
          --subst-var-by pkgverHeader ${lib.escapeShellArg "pkgname=crychic-git
pkgver=0
epoch=1"} \
          --subst-var-by providesConflicts ${lib.escapeShellArg "provides=('crychic')
conflicts=('crychic')"} \
          --subst-var-by source 'git+$url.git' \
          --subst-var-by pkgverFunc ${lib.escapeShellArg finalAttrs.passthru.gitPkgverFunc}
        '';
      };
    };

    current = finalAttrs.passthru.variants.${variant};
  };
})
