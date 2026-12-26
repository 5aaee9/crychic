// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

// mediaSizeBadgeMinHeight is the shortest inline media box that still has
// room for the size badge below its centered placeholder.
const mediaSizeBadgeMinHeight = 96

// mediaDetails is what the viewer's details popover lists about a picture
// or video.
type mediaDetails struct {
	Name   string
	Size   int64
	Width  int
	Height int
	Format string
}

func (d mediaDetails) empty() bool {
	return d.Size <= 0 && (d.Width <= 0 || d.Height <= 0) && d.Format == ""
}

// lightboxMediaDetails reads the details the viewer can list from t.
func lightboxMediaDetails(t *lightboxTarget) mediaDetails {
	if t == nil {
		return mediaDetails{}
	}
	d := mediaDetails{
		Name:   strings.TrimSpace(t.Filename),
		Size:   t.Size,
		Width:  t.Width,
		Height: t.Height,
		Format: mediaFormatName(t.MIME, t.Filename),
	}
	if d.Size <= 0 && len(t.Data) > 0 {
		d.Size = int64(len(t.Data))
	}
	return d
}

// mediaFormatName names a file's format the way people know it, such as
// JPEG or MP4, from its MIME type, else from its file name's extension.
func mediaFormatName(mimeType, filename string) string {
	if mt, _, err := mime.ParseMediaType(mimeType); err == nil {
		if _, sub, ok := strings.Cut(mt, "/"); ok && sub != "" {
			sub = strings.TrimPrefix(sub, "x-")
			sub = strings.TrimPrefix(sub, "vnd.")
			sub, _, _ = strings.Cut(sub, "+")
			switch sub {
			case "quicktime":
				return "MOV"
			case "matroska":
				return "MKV"
			case "msvideo":
				return "AVI"
			case "icon", "microsoft.icon":
				return "ICO"
			case "octet-stream":
				sub = ""
			}
			if sub != "" {
				return strings.ToUpper(sub)
			}
		}
	}
	if ext := strings.TrimPrefix(filepath.Ext(strings.TrimSpace(filename)), "."); ext != "" && len(ext) <= 5 {
		up := strings.ToUpper(ext)
		if up == "JPG" {
			return "JPEG"
		}
		return up
	}
	return ""
}

// formatPixelDimensions writes a picture's size in pixels, width first.
func formatPixelDimensions(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("%d × %d", w, h)
}

// mediaSizeBadge shows a media file's size in the corner of its inline
// box, styled like a video's duration badge.
func (a *App) mediaSizeBadge(size func() int64) core.Node {
	return core.View{
		TestID:        "message-media-size",
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			return core.Style{
				Position:     core.Absolute,
				Right:        core.Pt(uiPt(6)),
				Bottom:       core.Pt(uiPt(6)),
				Padding:      edgesXY(uiPt(6), uiPt(2)),
				CornerRadius: uiPt(6),
				Background:   a.roles().Popover,
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return formatByteSize(size()) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:    uiPt(11.5),
						FontWeight:  core.FontWeightMedium,
						FontVariant: core.FontTabularNums,
						Color:       a.roles().Text,
					}
				},
			},
		},
	}
}

// lightboxDetailsButton is the viewer's title bar button that opens a
// popover listing the file's name, size, resolution and format.
func (a *App) lightboxDetailsButton(cx *core.Scope, details func() mediaDetails, video func() bool) core.Node {
	open := core.NewSignal(cx, false)
	title := func() string {
		if video() {
			return locales.ModalVideoDetails(cx)
		}
		return locales.ModalImageDetails(cx)
	}
	trigger := a.adwIconButtonFunc(cx, lucide.Info, title, open.Get, nil)
	trigger.TestID = "lightbox-details"
	trigger.Role = core.RoleButton
	return base.Popover{
		Open:          open.Get,
		OnOpenChange:  func(v bool, _ base.Reason) { open.Set(v) },
		Placement:     core.PlaceBottom,
		Align:         core.AlignEnd,
		Offset:        uiPt(6),
		Margin:        uiPt(8),
		LabelFunc:     title,
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(-4)}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.98}},
		PopupStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(280)),
				MaxWidth:     core.Pct(92),
				CornerRadius: uiPt(12),
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Color:        p.Text,
				FontFamily:   a.effectiveUIFontFamilyOverride(),
				Overflow:     core.Hidden,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Trigger: trigger,
		Children: []core.Node{
			core.Show{
				When: open.Get,
				Then: func(cx *core.Scope) core.Node { return a.lightboxDetailsContent(cx, details, title) },
			},
		},
	}
}

func (a *App) lightboxDetailsContent(cx *core.Scope, details func() mediaDetails, title func() string) core.Node {
	row := func(label func() string, value func() string) core.Node {
		return core.Show{
			When: func() bool { return value() != "" },
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: uiPt(12)},
					Children: []core.Node{
						core.Text{
							ContentFunc: label,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightMedium, Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
							},
						},
						core.Text{
							ContentFunc: value,
							MaxLines:    1,
							Selectable:  core.SelectableOn,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text, FontVariant: core.FontTabularNums, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
							},
						},
					},
				}
			},
		}
	}
	return core.View{
		TestID: "lightbox-details-popover",
		Style:  core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(14)}, Gap: uiPt(10)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(14.5), FontWeight: core.FontWeightBold, Color: a.roles().Text}
						},
					},
					core.Show{
						When: func() bool { return details().Name != "" },
						Then: func(*core.Scope) core.Node {
							return core.Text{
								ContentFunc:   func() string { return details().Name },
								MaxLines:      2,
								EllipsizeMode: core.EllipsizeMiddle,
								Selectable:    core.SelectableOn,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
								},
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{Gap: uiPt(6)},
				Children: []core.Node{
					row(func() string { return locales.ModalMediaSize(cx) }, func() string { return formatByteSize(details().Size) }),
					row(func() string { return locales.ModalMediaResolution(cx) }, func() string {
						d := details()
						return formatPixelDimensions(d.Width, d.Height)
					}),
					row(func() string { return locales.ModalMediaFormat(cx) }, func() string { return details().Format }),
				},
			},
		},
	}
}
