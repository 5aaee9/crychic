// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/mediacodec"
)

const subpageMediaFormats = "media-formats"

// mediaFormat is one row of the media formats page: its test ID, the
// format's name and the media type, codecs included, it is checked as.
type mediaFormat struct {
	id, name, mime string
}

var imageFormats = []mediaFormat{
	{"jpeg", "JPEG", "image/jpeg"},
	{"png", "PNG", "image/png"},
	{"gif", "GIF", "image/gif"},
	{"webp", "WebP", "image/webp"},
	{"bmp", "BMP", "image/bmp"},
	{"avif", "AVIF", "image/avif"},
	{"heic", "HEIC", "image/heic"},
	{"tiff", "TIFF", "image/tiff"},
	{"jxl", "JPEG XL", "image/jxl"},
}

var playbackFormats = []mediaFormat{
	{"mp4-h264", "MP4 · H.264", `video/mp4; codecs="avc1.42E01E"`},
	{"mp4-hevc", "MP4 · HEVC", `video/mp4; codecs="hvc1.1.6.L93.B0"`},
	{"mp4-av1", "MP4 · AV1", `video/mp4; codecs="av01.0.05M.08"`},
	{"webm-vp8", "WebM · VP8", `video/webm; codecs="vp8"`},
	{"webm-vp9", "WebM · VP9", `video/webm; codecs="vp9"`},
	{"webm-av1", "WebM · AV1", `video/webm; codecs="av01.0.05M.08"`},
	{"mp4-aac", "MP4 · AAC", `audio/mp4; codecs="mp4a.40.2"`},
	{"mp3", "MP3", `audio/mpeg; codecs="mp3"`},
	{"ogg-opus", "Ogg · Opus", `audio/ogg; codecs="opus"`},
	{"flac", "FLAC", "audio/flac"},
	{"wav", "WAV", "audio/wav"},
}

// mediaFormatSupport is what this machine does with a format: whether it
// reads it and the decoders that do.
type mediaFormatSupport struct {
	support  core.MediaSupport
	decoders []string
}

// mediaFormatReport holds each format's support by its media type.
type mediaFormatReport map[string]mediaFormatSupport

// probeMediaFormats asks mediacodec about every format the page lists. It
// may load libraries and start players, so it runs off the UI goroutine.
func probeMediaFormats() mediaFormatReport {
	report := mediaFormatReport{}
	for _, f := range imageFormats {
		decoders, _ := mediacodec.ImageDecoders(f.mime)
		report[f.mime] = mediaFormatSupport{support: mediacodec.CanDecodeImage(f.mime), decoders: decoders}
	}
	for _, f := range playbackFormats {
		report[f.mime] = mediaFormatSupport{support: mediacodec.CanPlay(f.mime), decoders: mediacodec.PlaybackDecoders(f.mime)}
	}
	return report
}

// mediaFormatsRow opens the media formats page.
func (s *settingsState) mediaFormatsRow(cx *core.Scope) core.Node {
	return withTestID(s.app.adwActionRowFunc(
		cx,
		func() string { return locales.SettingsDevMediaFormats(cx) },
		nil,
		adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
			},
		}),
		func() { s.pushSubpage(subpageMediaFormats) },
	), "settings-dev-media-formats")
}

func (s *settingsState) showMediaFormats() bool {
	return s.activeSection() == "development" && s.currentSubpage() == subpageMediaFormats
}

// mediaFormatsPage lists whether this machine reads each common picture,
// video and audio format, checked each time the page opens.
func (s *settingsState) mediaFormatsPage(cx *core.Scope) core.Node {
	report := core.NewSignalFunc(cx, mediaFormatReport(nil), nil)
	go func() {
		r := probeMediaFormats()
		cx.Post(func() { report.Set(r) })
	}()
	rows := func(formats []mediaFormat) []core.Node {
		out := make([]core.Node, 0, len(formats))
		for _, f := range formats {
			out = append(out, s.mediaFormatRow(cx, f, report))
		}
		return out
	}
	return core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		core.View{
			Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
			Children: []core.Node{
				s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevFormatsImages(cx) }, nil, rows(imageFormats)...),
				s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevFormatsPlayback(cx) }, nil, rows(playbackFormats)...),
			},
		},
	}}
}

func (s *settingsState) mediaFormatRow(cx *core.Scope, f mediaFormat, report *core.Signal[mediaFormatReport]) core.Node {
	result := func() (mediaFormatSupport, bool) {
		r := report.Get()
		if r == nil {
			return mediaFormatSupport{}, false
		}
		return r[f.mime], true
	}
	row := s.app.adwActionRowFunc(
		cx,
		func() string { return f.name },
		func() string {
			r, ok := result()
			switch {
			case !ok:
				return locales.SettingsDevFormatChecking(cx)
			case r.support == core.MediaProbably && len(r.decoders) > 0:
				return strings.Join(r.decoders, ", ")
			case r.support == core.MediaProbably:
				return locales.SettingsDevFormatSupported(cx)
			case r.support == core.MediaMaybe:
				return locales.SettingsDevFormatMaybe(cx)
			}
			return locales.SettingsDevFormatUnsupported(cx)
		},
		core.Show{
			When: func() bool { return report.Get() == nil },
			Then: func(cx *core.Scope) core.Node {
				return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
			},
			Else: func(cx *core.Scope) core.Node {
				return adwRowTrailingIcon(core.Icon{
					SVGFunc: func() *core.SVG {
						r, _ := result()
						switch r.support {
						case core.MediaProbably:
							return lucide.CircleCheck()
						case core.MediaMaybe:
							return lucide.CircleQuestionMark()
						}
						return lucide.TriangleAlert()
					},
					StyleFunc: func() core.Style {
						r, _ := result()
						color := s.app.roles().Warning
						switch r.support {
						case core.MediaProbably:
							color = s.app.roles().Success
						case core.MediaMaybe:
							color = s.app.roles().TextSecondary
						}
						return core.Style{FontSize: uiPt(16), Color: color}
					},
				})
			},
		},
		nil,
	)
	return withTestID(row, "settings-format-"+f.id)
}
