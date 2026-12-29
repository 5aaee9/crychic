// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/mxhtml"
	"crychic/internal/state"
	"crychic/internal/theme"
)

const mediaGridColumns = 3

type attachTab uint8

const (
	attachTabMedia attachTab = iota
	attachTabFiles
	attachTabLinks
)

// linkAttachment is the index-th web link of parent's text.
type linkAttachment struct {
	parent *state.Message
	index  int
	url    string
}

func (item linkAttachment) key() string {
	return strconv.Itoa(item.index) + ":" + cmp.Or(string(item.parent.EventID), item.parent.TransactionID)
}

// messageLinks returns the web links m's text shows, in order and each
// once, read through the same link rewriting its row renders with, so
// Matrix permalinks stay pills and are left out.
func messageLinks(m *state.Message) []string {
	if m == nil || m.IsRedacted || m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable {
		return nil
	}
	switch event.MessageType(m.MsgType) {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		return nil
	}
	var doc textview.Document
	if isFormattedMessage(m) {
		if !strings.Contains(m.FormattedBody, "http") {
			return nil
		}
		doc = mxhtml.Parse(m.FormattedBody)
	} else {
		if !strings.Contains(m.Body, "http") {
			return nil
		}
		doc = plainTextLinksDocument(m.Body)
	}
	var urls []string
	mapDocumentInlines(rewriteDocumentLinks(doc), func(inlines []textview.Inline) []textview.Inline {
		return mapInlineTree(inlines, func(in textview.Inline, _ func([]textview.Inline) []textview.Inline) []textview.Inline {
			if c, ok := in.(textview.Custom); ok && c.Name == "link" {
				if u := c.Attributes["url"]; matrix.IsWebURL(u) && !slices.Contains(urls, u) {
					urls = append(urls, u)
				}
			}
			return []textview.Inline{in}
		})
	})
	return urls
}

type mediaGridRow struct {
	key     string
	columns int
	items   [mediaGridColumns]attachment
}

// attachmentsDialog presents shared media in a popup dialog when the window is
// too narrow to show the right sidebar inline.
func (a *App) attachmentsDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "attachments" && !a.allowsRightPane() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "attachments" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc:        func() string { return locales.AttachTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(540),
		MobileFullScreen: true,
		Body:             a.attachmentsPaneBody(cx, func() core.Points { return uiPt(138) }),
	})
}

// attachmentsPaneBody builds the shared Media/Files/Links content used in both the
// right sidebar and the narrow-window popup.
func (a *App) attachmentsPaneBody(cx *core.Scope, tileHeight func() core.Points) []core.Node {
	activeTab := core.NewSignal(cx, attachTabMedia)

	type attachSnap struct {
		roomID id.RoomID
		rev    uint64
		media  []attachment
		files  []attachment
		links  []linkAttachment
	}

	snapMemo := core.NewMemoFunc(cx, func() attachSnap {
		a.observeActiveTimeline()
		rid := a.selectedRoom.Get()
		var out attachSnap
		out.roomID = rid
		if rid == "" {
			return out
		}
		a.store.WithRLock(func(st *state.Store) {
			out.rev = st.TimelineRev[rid]
			tl := st.Timelines[rid]
			for i := len(tl) - 1; i >= 0; i-- {
				m := tl[i]
				if m == nil || m.IsRedacted {
					continue
				}
				if len(m.Gallery) > 0 {
					parent := *m
					for index, media := range parent.Gallery {
						item := attachment{&parent, index}
						if galleryVisual(media) {
							out.media = append(out.media, item)
						} else {
							out.files = append(out.files, item)
						}
					}
				} else if isViewerMessage(m) {
					out.media = append(out.media, attachment{parent: m})
				} else if isAttachmentMessage(m) {
					out.files = append(out.files, attachment{parent: m})
				}
				for index, u := range messageLinks(m) {
					out.links = append(out.links, linkAttachment{m, index, u})
				}
			}
		})
		return out
	}, func(x, y attachSnap) bool {
		return x.roomID == y.roomID && x.rev == y.rev
	})

	mediaRows := func() []mediaGridRow {
		imgs := snapMemo.Get().media
		rows := make([]mediaGridRow, 0, (len(imgs)+mediaGridColumns-1)/mediaGridColumns)
		for i := 0; i < len(imgs); i += mediaGridColumns {
			row := mediaGridRow{key: imgs[i].key(), columns: mediaGridColumns}
			copy(row.items[:], imgs[i:])
			rows = append(rows, row)
		}
		return rows
	}

	fileList := func() []attachment {
		return snapMemo.Get().files
	}

	linkList := func() []linkAttachment {
		return snapMemo.Get().links
	}

	tabButton := func(tab attachTab, label func() string, countFn func() int) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) { activeTab.Set(tab) },
			StyleFunc: func() core.Style {
				p := a.roles()
				selected := activeTab.Get() == tab
				bg := core.Transparent
				if selected {
					bg = p.Active
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(uiPt(30)),
					CornerRadius:   uiPt(7),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.Hover},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						l := label()
						if c := countFn(); c > 0 {
							return locales.AttachTabCount(cx, l, strconv.Itoa(c))
						}
						return l
					},
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextMuted
						if activeTab.Get() == tab {
							c = p.Text
						}
						return core.Style{
							FontSize:   uiPt(13),
							FontWeight: core.FontWeightSemibold,
							Color:      c,
						}
					},
				},
			},
		}
	}

	// tabPanel shows tab's scrolling list while it has items and its empty
	// state otherwise.
	tabPanel := func(tab attachTab, countFn func() int, list func(cx *core.Scope) core.Node, emptyIcon func() *core.SVG, emptyTitle, emptyDesc func(*core.Scope) string) core.Node {
		return core.Show{
			When: func() bool { return activeTab.Get() == tab },
			Then: func(cx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return countFn() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.Scroll{
							Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Children: []core.Node{list(cx)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								a.adwStatusPageFunc(cx, emptyIcon, func() string { return emptyTitle(cx) }, func() string { return emptyDesc(cx) }),
							},
						}
					},
				}
			},
		}
	}

	mediaCount := func() int { return len(snapMemo.Get().media) }
	fileCount := func() int { return len(snapMemo.Get().files) }
	linkCount := func() int { return len(snapMemo.Get().links) }

	return []core.Node{
		core.View{
			Style: core.Style{
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				Gap:         uiPt(4),
				Padding:     core.Edges{Left: uiPt(12), Top: uiPt(10), Right: uiPt(12), Bottom: uiPt(10)},
				Borders:     core.Edges{Bottom: 1},
				BorderColor: theme.ColorHairline,
			},
			Children: []core.Node{
				tabButton(attachTabMedia, func() string { return locales.AttachTabMedia(cx) }, mediaCount),
				tabButton(attachTabFiles, func() string { return locales.AttachTabFiles(cx) }, fileCount),
				tabButton(attachTabLinks, func() string { return locales.AttachTabLinks(cx) }, linkCount),
			},
		},
		tabPanel(attachTabMedia, mediaCount, func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.All(uiPt(12)), Gap: uiPt(6)},
				Children: []core.Node{
					core.Each(mediaRows, func(r mediaGridRow) string { return r.key }, func(cx *core.Scope, rowAt func() mediaGridRow, _ func() int) core.Node {
						return a.attachmentImageRow(cx, rowAt, uiPt(6), tileHeight, false, false)
					}),
				},
			}
		}, lucide.Image, locales.AttachNoMediaTitle, locales.AttachNoMediaDesc),
		tabPanel(attachTabFiles, fileCount, func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.All(uiPt(8)), Gap: uiPt(2)},
				Children: []core.Node{
					core.Each(fileList, attachment.key, func(cx *core.Scope, itemAt func() attachment, _ func() int) core.Node {
						return a.attachmentFileRow(cx, itemAt, false, false)
					}),
				},
			}
		}, lucide.FileText, locales.AttachNoFilesTitle, locales.AttachNoFilesDesc),
		tabPanel(attachTabLinks, linkCount, func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.All(uiPt(8)), Gap: uiPt(8)},
				Children: []core.Node{
					core.Each(linkList, linkAttachment.key, a.attachmentLinkRow),
				},
			}
		}, lucide.Link, locales.AttachNoLinksTitle, locales.AttachNoLinksDesc),
	}
}

func (a *App) attachmentImageRow(cx *core.Scope, rowAt func() mediaGridRow, gap core.Points, tileHeight func() core.Points, inMessage, inThread bool) core.Node {
	row := core.View{Style: core.Style{Direction: core.Row, Gap: gap}}
	for column := range rowAt().columns {
		row.Children = append(row.Children, a.attachmentImageTile(cx, func() attachment { return rowAt().items[column] }, tileHeight, inMessage, inThread))
	}
	return row
}

const attachmentTileMaxEdge = 320

// attachmentTileRadius is the corner radius of an attachment tile.
const attachmentTileRadius core.Points = 8

func (a *App) attachmentImageTile(cx *core.Scope, itemAt func() attachment, tileHeight func() core.Points, inMessage, inThread bool) core.Node {
	return a.attachmentPictureTile(cx, itemAt, tileHeight, inMessage, inThread, false)
}

func (a *App) attachmentPictureTile(cx *core.Scope, itemAt func() attachment, tileHeight func() core.Points, inMessage, inThread, displayOnly bool) core.Node {
	msgAt := core.NewMemo(cx, func() *state.Message { return itemAt().message() }).Get
	shown := core.NewMemo(cx, func() bool { return a.mediaShown(msgAt()) }).Get
	style := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	tileStyle := func() core.Style {
		return core.Style{
			Width:          core.Pct(100),
			Height:         core.Pt(tileHeight()),
			Position:       core.Relative,
			CornerRadius:   uiPt(attachmentTileRadius),
			Overflow:       core.Hidden,
			Background:     theme.ColorCard,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Hover:          &core.Style{Opacity: core.Alpha(0.88)},
		}
	}
	return core.Show{
		When: shown,
		Else: func(cx *core.Scope) core.Node {
			// Empty slots keep the last partial row of the attachments pane aligned.
			return core.View{Style: style, Children: []core.Node{core.Show{
				When: func() bool { return msgAt() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.MediaShowHidden(cx) },
						OnPress:   func(core.PressEvent) { a.revealMedia(msgAt()) },
						StyleFunc: tileStyle,
						Children:  []core.Node{a.hiddenMediaPlaceholder(cx)},
					}
				},
			}}}
		},
		Then: func(cx *core.Scope) core.Node {
			ref := func(size int) media.Ref {
				if !shown() {
					return media.Ref{}
				}
				return media.MessageMediaRef(msgAt(), size)
			}
			// Reuse cached timeline pixels instead of requesting the tile size again.
			picture := a.trackMedia(cx, func() media.Ref { return ref(attachmentTileMaxEdge) }, func() media.Ref { return ref(inlineImageMaxEdge) })
			var tileRef core.Ref
			openLightbox := func() {
				if m := msgAt(); !a.mediaShown(m) {
					a.revealMedia(m)
					return
				}
				target := itemAt().lightboxTarget()
				if a.rightPopup != nil && a.rightPopup.GetUntracked() != "" {
					a.closeMobilePopupInstant(func() { a.rightPopup.Set("") })
				}
				a.openLightboxFrom(cx, target, &tileRef, 0, uiPt(attachmentTileRadius))
			}
			tile := a.attachmentPicture(cx, msgAt, picture, openLightbox, nil, true)
			tile.Ref = &tileRef
			tile.StyleFunc = tileStyle
			if displayOnly {
				tile.OnPress = nil
				return core.View{Style: style, Children: []core.Node{tile}}
			}
			parentAt := func() *state.Message { return itemAt().parent }
			if inMessage {
				return a.adwUnifiedMessageContextMenu(cx, style, nil, tile, messageMenuTarget{
					Kind:         messageMenuMedia,
					Message:      parentAt,
					Media:        msgAt,
					InThread:     inThread,
					OpenLightbox: openLightbox,
				})
			}
			return a.adwAttachmentPaneContextMenu(style, nil, tile, messageMenuTarget{
				Kind:            messageMenuAttachmentPane,
				Message:         parentAt,
				Media:           msgAt,
				OpenLightbox:    openLightbox,
				OnJumpToMessage: a.attachmentPaneJump(parentAt),
			})
		},
	}
}

// attachmentPicture keeps reveal, retry and open in the same order on tiles,
// inline pictures and map thumbnails. The caller owns the box and media ref.
func (a *App) attachmentPicture(cx *core.Scope, msgAt func() *state.Message, picture *mediaHandle, open func(), mapLabel func() string, tile bool) core.View {
	shown := func() bool { return a.mediaShown(msgAt()) }
	fit, spinner, badge := core.Contain, uiPt(20), uiPt(44)
	if tile {
		fit, spinner, badge = core.Cover, uiPt(18), uiPt(32)
	}
	placeholder := a.mediaPlaceholder(msgAt)
	failed := a.mediaFailedIcon(uiPt(16))
	if mapLabel != nil {
		failed = a.mediaFailedIcon(uiPt(22))
		placeholder = func(*core.Scope) core.Node {
			return core.Icon{SVG: lucide.MapPin(), Style: core.Style{FontSize: uiPt(22), Color: theme.ColorTextFaint}}
		}
	}
	return core.View{
		LabelFunc: func() string {
			if !shown() {
				return locales.MediaShowHidden(cx)
			}
			if picture.Failed() {
				return locales.CommonRetry(cx)
			}
			if mapLabel != nil {
				return mapLabel()
			}
			m := msgAt()
			switch {
			case m != nil && m.IsSticker:
				return locales.MsgViewStickerLabel(cx)
			case isVideoMessage(m):
				return locales.AttachPlayVideoLabel(cx)
			}
			return locales.AttachViewImageLabel(cx)
		},
		OnPress: func(core.PressEvent) {
			m := msgAt()
			if m == nil {
				return
			}
			if !a.mediaShown(m) {
				a.revealMedia(m)
				return
			}
			if picture.Failed() {
				picture.Retry()
				return
			}
			open()
		},
		Children: []core.Node{
			core.Show{
				When: shown,
				Then: func(*core.Scope) core.Node {
					return picture.View(mediaViewSpec{
						Fit: fit, Style: fillBox,
						Backdrop: func() bool { m := msgAt(); return mapLabel == nil && m != nil && !m.IsSticker },
						Loading: func(*core.Scope) core.Node {
							return picture.LoadingRing(spinner, uiPt(2), func() core.Color { return a.roles().TextSubtle })
						},
						Failed: failed, Placeholder: placeholder,
					})
				},
				Else: a.hiddenMediaPlaceholder,
			},
			core.Show{
				When: func() bool { return shown() && isVideoMessage(msgAt()) },
				Then: func(*core.Scope) core.Node {
					return a.videoBadges(func() time.Duration {
						if m := msgAt(); m != nil {
							return m.MediaDuration
						}
						return 0
					}, badge)
				},
			},
		},
	}
}

// inlineMediaRadius is the corner radius of a picture in the timeline.
const inlineMediaRadius core.Points = 10

func (a *App) timelinePicture(cx *core.Scope, msgAt func() *state.Message, mediaWidth func() core.Points, pointerEvents func() core.PointerEvents) core.Node {
	shown := func() bool { return a.mediaShown(msgAt()) }
	picture := a.trackMedia(cx, func() media.Ref {
		m := msgAt()
		if m == nil || !a.mediaShown(m) {
			return media.Ref{}
		}
		return media.MessageMediaRef(m, inlineImageMaxEdge)
	}, nil)

	boxSize := func() (core.Points, core.Points) {
		m := msgAt()
		if m == nil {
			return uiPt(core.Points(240)), uiPt(core.Points(160))
		}
		return inlineImageBoxSizeScaled(m.MediaWidth, m.MediaHeight, m.IsSticker, a.chatImageScaleFactor(), mediaWidth())
	}
	// The file size shows until the picture does, so people know
	// what a hidden or still loading picture will cost to fetch.
	showSize := func() bool {
		m := msgAt()
		if m == nil || m.IsSticker || m.MediaSize <= 0 || picture.Shown() {
			return false
		}
		_, h := boxSize()
		return h >= uiPt(core.Points(mediaSizeBadgeMinHeight))
	}

	var mediaRef core.Ref
	view := a.attachmentPicture(cx, msgAt, picture, func() {
		if m := msgAt(); m != nil {
			a.openLightboxFrom(cx, lightboxTargetFromMessage(m), &mediaRef, 0, uiPt(inlineMediaRadius))
		}
	}, nil, false)
	view.TestID = "message-media"
	view.Ref = &mediaRef
	view.StyleFunc = func() core.Style {
		p := a.roles()
		m := msgAt()
		w, h := boxSize()
		bg := p.Card
		bw := core.Points(1)
		if m != nil && m.IsSticker && shown() {
			bg = core.Transparent
			bw = 0
		}
		return core.Style{
			AlignSelf:      core.AlignStart,
			Width:          core.Pt(w),
			Height:         core.Pt(h),
			Margin:         core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
			Position:       core.Relative,
			CornerRadius:   uiPt(inlineMediaRadius),
			Overflow:       core.Hidden,
			Background:     bg,
			BorderWidth:    bw,
			BorderColor:    p.Border,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			PointerEvents:  pointerEvents(),
		}
	}
	view.Children = append(view.Children, core.Show{
		When: showSize,
		Then: func(*core.Scope) core.Node {
			return a.mediaSizeBadge(func() int64 {
				if m := msgAt(); m != nil {
					return m.MediaSize
				}
				return 0
			})
		},
	})
	return view
}

func (a *App) mediaPlaceholder(msgAt func() *state.Message) func(*core.Scope) core.Node {
	return func(*core.Scope) core.Node {
		if isVideoMessage(msgAt()) {
			// The play button marks a video without a thumbnail.
			return core.Group{}
		}
		return core.Icon{
			SVG:   lucide.Image(),
			Style: core.Style{FontSize: uiPt(22), Color: theme.ColorTextFaint},
		}
	}
}

// attachmentFileRow renders a file/audio/video attachment in the exact inline
// file row style, without an outer card border.
func (a *App) attachmentFileRow(cx *core.Scope, itemAt func() attachment, inMessage, inThread bool) core.Node {
	textScale := func() float32 {
		if inMessage {
			return a.chatTextScaleFactor()
		}
		return 1
	}
	msgAt := core.NewMemo(cx, func() *state.Message { return itemAt().message() }).Get
	trigger := a.attachmentFileContent(cx, msgAt, textScale, inMessage, false)
	parentAt := func() *state.Message { return itemAt().parent }
	if inMessage {
		return a.adwUnifiedMessageContextMenu(cx, core.Style{}, nil, trigger, messageMenuTarget{
			Kind:     messageMenuFile,
			Message:  parentAt,
			Media:    msgAt,
			InThread: inThread,
		})
	}
	return a.adwAttachmentPaneContextMenu(core.Style{}, nil, trigger, messageMenuTarget{
		Kind:            messageMenuAttachmentPane,
		Message:         parentAt,
		Media:           msgAt,
		OnJumpToMessage: a.attachmentPaneJump(parentAt),
	})
}

func (a *App) attachmentFileContent(cx *core.Scope, msgAt func() *state.Message, textScale func() float32, inMessage, standalone bool) core.View {
	dlState := func() (downloadItem, bool) {
		m := msgAt()
		if m == nil {
			return downloadItem{}, false
		}
		return a.downloadForMXC(m.MediaMXC)
	}
	isDownloading := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadActive
	}
	isSaved := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadDone && dl.Path != ""
	}

	savedLabel := func() string {
		dl, _ := dlState()
		if standalone {
			return locales.DlShowInFolderLower(cx)
		}
		return a.savedDownloadLabel(cx, dl)
	}
	row := core.View{
		LabelFunc: func() string {
			if isSaved() {
				return savedLabel()
			}
			if isDownloading() {
				return locales.AttachDownloadingLabel(cx)
			}
			return locales.AttachDownloadLabel(cx)
		},
		Tooltip: a.tooltipFunc(func() string {
			if isSaved() {
				return savedLabel()
			}
			if isDownloading() {
				return locales.AttachDownloading(cx)
			}
			return locales.AttachDownload(cx)
		}),
		OnPress: func(core.PressEvent) {
			a.downloadOrRevealAttachment(cx, msgAt())
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,

				Gap:          uiPt(12),
				Padding:      edgesXY(uiPt(10), uiPt(9)),
				CornerRadius: uiPt(10),
				Background:   core.Transparent,
				Hover:        &core.Style{Background: theme.ColorHover},
			}
			if standalone {
				st.Padding = edgesXY(uiPt(11), uiPt(9))
				st.Gap = uiPt(10)
				st.CornerRadius = 0
			} else if inMessage {
				st.MinHeight = core.Pt(galleryFileRowHeight(textScale()))
			}
			return st
		},
		Children: []core.Node{
			// Leading 36x36 neutral file-type icon
			core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(36)),
					Height:         core.Pt(uiPt(36)),
					FlexShrink:     core.NoShrink,
					CornerRadius:   uiPt(8),
					Background:     theme.ColorHover,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							return attachmentIcon(msgAt())
						},
						Style: core.Style{FontSize: uiPt(17), Color: theme.ColorTextSecondary},
					},
				},
			},
			// Filename + metadata / live download progress
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return attachmentTitle(locales.For(cx), msgAt()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   scalePt(uiPt(13.5), textScale()),
								FontWeight: core.FontWeightSemibold,
								Color:      theme.ColorText,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if dl, ok := dlState(); ok {
								switch dl.Status {
								case downloadActive:
									if dl.Total > 0 {
										return locales.AttachDownloadingProgress(cx, formatByteSize(dl.Downloaded), formatByteSize(dl.Total), fmt.Sprintf("%.0f", dl.progressPct()))
									}
									return locales.AttachDownloading(cx)
								case downloadPaused:
									if dl.Total > 0 {
										return locales.DlPausedProgress(cx, formatByteSize(dl.Downloaded), formatByteSize(dl.Total), fmt.Sprintf("%.0f", dl.progressPct()))
									}
									return locales.DlPaused(cx)
								case downloadDone:
									if meta := attachmentMeta(locales.For(cx), msgAt()); meta != "" {
										return locales.AttachSavedWithMeta(cx, meta)
									}
									return locales.AttachSaved(cx)
								}
							}
							return attachmentMeta(locales.For(cx), msgAt())
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextMuted
							if isDownloading() {
								c = p.Accent
							}
							return core.Style{FontSize: scalePt(uiPt(11.5), textScale()), Color: c}
						},
					},
				},
			},
			// Trailing download / live progress ring / show-in-folder icon
			core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(28)),
					Height:         core.Pt(uiPt(28)),
					FlexShrink:     core.NoShrink,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Show{
						When: isDownloading,
						Then: func(cx *core.Scope) core.Node {
							return nsui.ProgressRing{
								Value: func() float32 {
									dl, _ := dlState()
									return dl.progressPct()
								},
								Indeterminate: func() bool {
									dl, _ := dlState()
									return dl.Total <= 0
								},
								Size:      uiPt(18),
								LineWidth: uiPt(2.2),
								Tint:      func() core.Color { return a.roles().Accent },
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: isSaved,
								Then: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVGFunc: func() *core.SVG {
											dl, _ := dlState()
											return a.savedDownloadIcon(cx, dl)
										},
										Style: core.Style{FontSize: uiPt(15), Color: theme.ColorText},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG:   lucide.Download(),
										Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
									}
								},
							}
						},
					},
				},
			},
		},
	}
	return core.View{
		Children: []core.Node{
			row,
			core.Show{
				When: func() bool { return isSchemeAttachment(msgAt()) },
				Then: func(cx *core.Scope) core.Node {
					if standalone {
						return core.Group{
							core.View{Style: core.Style{Height: core.Pt(1), Background: theme.ColorHairline}},
							a.schemeImportRow(cx, msgAt, textScale, false),
						}
					}
					return a.schemeImportRow(cx, msgAt, textScale, true)
				},
			},
		},
	}
}

func (a *App) timelineFileCard(cx *core.Scope, msgAt func() *state.Message, pointerEvents func() core.PointerEvents) core.Node {
	card := a.attachmentFileContent(cx, msgAt, a.chatTextScaleFactor, true, true)
	card.TestID = "message-attachment"
	card.StyleFunc = func() core.Style {
		return core.Style{
			AlignSelf:     core.AlignStart,
			MaxWidth:      core.Pt(uiPt(360)),
			Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
			CornerRadius:  uiPt(10),
			Overflow:      core.Hidden,
			Background:    theme.ColorCard,
			BorderWidth:   1,
			BorderColor:   theme.ColorBorder,
			PointerEvents: pointerEvents(),
		}
	}
	return card
}

// attachmentPaneJump closes the narrow-window popup and jumps to the
// message an attachment pane row came from.
func (a *App) attachmentPaneJump(parentAt func() *state.Message) func(*core.Scope) {
	return func(*core.Scope) {
		if p := parentAt(); p != nil && p.EventID != "" {
			if a.rightPopup != nil && a.rightPopup.Get() != "" {
				a.rightPopup.Set("")
			}
			a.jumpToMessageFrom(p.RoomID, p.EventID, "")
		}
	}
}

// attachmentLinkRow shows a shared link as a social preview card: bundled or
// homeserver-fetched thumbnail, title, description/site name, destination host,
// and who sent it when. Falls back to the link icon and URL when no preview is
// available.
func (a *App) attachmentLinkRow(cx *core.Scope, itemAt func() linkAttachment, _ func() int) core.Node {
	urlAt := func() string { return itemAt().url }
	parentAt := func() *state.Message { return itemAt().parent }

	previewKey := func() (urlPreviewKey, bool) {
		a.observeURLPreviewPolicy()
		item := itemAt()
		if item.url == "" || item.parent == nil || hidesLinkPreview(item.parent) {
			return urlPreviewKey{}, false
		}
		if lp := linkPreviewOf(item.parent); lp != nil && lp.URL == item.url {
			return urlPreviewKey{}, false
		}
		if p := a.urlPreviewService(); p == nil || !p.URLPreviewsAllowed(item.parent.RoomID) {
			return urlPreviewKey{}, false
		}
		return urlPreviewKey{room: item.parent.RoomID, url: item.url}, true
	}

	fetched := a.trackURLPreview(cx, previewKey)

	previewAt := func() *state.LinkPreview {
		item := itemAt()
		if item.parent == nil {
			return nil
		}
		if lp := linkPreviewOf(item.parent); lp != nil && lp.URL == item.url {
			return lp
		}
		k, ok := previewKey()
		if !ok {
			return nil
		}
		if p, ok := fetched.Get(); ok {
			if p != nil && p.URL == k.url {
				return p
			}
			return nil
		}
		return a.urlPreviewService().PeekURLPreview(k.url)
	}

	title := func() string {
		if t := linkPreviewTitle(previewAt()); t != "" {
			return t
		}
		return linkDestination(urlAt())
	}
	detail := func() string {
		if p := previewAt(); p != nil {
			if p.Title != "" && p.Description != "" {
				return p.Description
			}
			if p.SiteName != "" {
				return p.SiteName
			}
		}
		return urlAt()
	}
	meta := func() string {
		m := parentAt()
		sent := locales.AttachLinkMeta(cx, m.SenderName, formatSidebarTimestamp(locales.For(cx), m.Timestamp))
		if p := previewAt(); p != nil {
			if host := linkPreviewHost(p); host != "" {
				return host + " · " + sent
			}
		}
		return sent
	}
	imageRef := func() media.Ref {
		p := previewAt()
		if p == nil || p.ImageMXC == "" || !a.mediaShown(parentAt()) {
			return media.Ref{}
		}
		return media.Ref{MXC: p.ImageMXC, File: p.ImageFile, MIME: p.ImageMime, Use: media.Inline, Size: int(uiPt(linkPreviewThumbSize)) * 2}
	}
	fallbackIcon := func(*core.Scope) core.Node {
		return core.Icon{
			SVG:   lucide.Link(),
			Style: core.Style{FontSize: uiPt(18), Color: theme.ColorTextSecondary},
		}
	}

	row := core.View{
		TestID:    "attachment-link-card",
		LabelFunc: func() string { return formatLinkMenuOpenLabel(locales.For(cx), urlAt()) },
		Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), urlAt()) }),
		OnPress:   func(core.PressEvent) { cx.OpenURL(urlAt(), nil) },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(10),
			Padding:      edgesXY(uiPt(10), uiPt(9)),
			CornerRadius: uiPt(10),
			Overflow:     core.Hidden,
			Cursor:       core.CursorPointer,
			Background:   theme.ColorCard,
			BorderWidth:  1,
			BorderColor:  theme.ColorBorder,
			Hover:        &core.Style{Background: theme.ColorHover},
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(linkPreviewThumbSize)),
					Height:         core.Pt(uiPt(linkPreviewThumbSize)),
					FlexShrink:     core.NoShrink,
					CornerRadius:   uiPt(8),
					Overflow:       core.Hidden,
					Background:     theme.ColorHover,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return imageRef().MXC != "" },
						Then: func(cx *core.Scope) core.Node {
							picture := a.trackMedia(cx, imageRef, nil)
							return picture.View(mediaViewSpec{
								Fit:         core.Cover,
								Style:       fillBox,
								Failed:      a.mediaFailedIcon(uiPt(18)),
								Placeholder: fallbackIcon,
							})
						},
						Else: fallbackIcon,
					},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						Style:       core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: theme.ColorText},
					},
					core.Text{
						ContentFunc: detail,
						MaxLines:    1,
						Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextSecondary},
					},
					core.Text{
						ContentFunc: meta,
						MaxLines:    1,
						Style:       core.Style{FontSize: uiPt(11.5), Color: theme.ColorTextMuted},
					},
				},
			},
		},
	}
	return a.adwAttachmentPaneContextMenu(core.Style{}, nil, row, messageMenuTarget{
		Kind:            messageMenuAttachmentPane,
		Message:         parentAt,
		HoveredLink:     urlAt,
		OnJumpToMessage: a.attachmentPaneJump(parentAt),
	})
}
