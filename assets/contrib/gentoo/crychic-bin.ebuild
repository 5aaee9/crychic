EAPI=8
inherit xdg
DESCRIPTION="Matrix client"
HOMEPAGE="https://github.com/crychic-dev/crychic"
SRC_URI="
  amd64? ( ${HOMEPAGE}/releases/download/v${PV}/crychic-${PV}-linux-x86_64.tar.gz )
  arm64? ( ${HOMEPAGE}/releases/download/v${PV}/crychic-${PV}-linux-aarch64.tar.gz )
"
S="${WORKDIR}"
LICENSE="AGPL-3+"
SLOT="0"
KEYWORDS="~amd64 ~arm64"
RESTRICT="strip mirror"
RDEPEND="sys-libs/glibc >=gui-libs/gtk-4.14:4 x11-themes/hicolor-icon-theme"

src_install() {
    dobin crychic-*/bin/crychic
    insinto /usr/share
    doins -r crychic-*/share/*
}
