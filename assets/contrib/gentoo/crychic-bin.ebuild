EAPI=8
inherit optfeature xdg
DESCRIPTION="Matrix client"
HOMEPAGE="https://github.com/crychic-dev/crychic"
SRC_URI="
  amd64? ( ${HOMEPAGE}/releases/download/v${PV}/crychic-${PV}-linux-x86_64.tar.gz )
  arm64? ( ${HOMEPAGE}/releases/download/v${PV}/crychic-${PV}-linux-aarch64.tar.gz )
"
S="${WORKDIR}"
LICENSE="AGPL-3+ GPL-3+ LGPL-2.1+"
SLOT="0"
KEYWORDS="~amd64 ~arm64"
RESTRICT="strip mirror"
RDEPEND="sys-libs/glibc >=gui-libs/gtk-4.14:4 >=media-libs/libva-2.21 x11-libs/libdrm x11-themes/hicolor-icon-theme"

src_install() {
    # Crychic loads FFmpeg and TinyASR beside the executable.
    exeinto /opt/crychic
    doexe crychic-*/lib/crychic/*
    dosym -r /opt/crychic/crychic /usr/bin/crychic
    insinto /usr/share
    doins -r crychic-*/share/*
}

pkg_postinst() {
    xdg_pkg_postinst
    optfeature "screen sharing, camera access and QR scanning" "media-video/pipewire[gstreamer] media-libs/gst-plugins-base"
    optfeature "V4L2 camera capture" media-plugins/gst-plugins-v4l2
    optfeature "echo cancellation and noise suppression in calls" "media-plugins/gst-plugins-webrtc media-plugins/gst-plugins-pulse"
    optfeature "native Opus encoding and decoding" media-libs/opus
    optfeature "native file chooser and system settings integration" sys-apps/xdg-desktop-portal
}
