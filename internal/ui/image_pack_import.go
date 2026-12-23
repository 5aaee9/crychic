// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

const imagePackImportTimeout = 3 * time.Minute

type imagePackImportRequest struct {
	target   matrix.ImagePackImportTarget
	roomName string
	packName string
	file     core.File
}

func (a *App) pickImagePackImport(cx *core.Scope, request imagePackImportRequest) {
	if a.matrix == nil || a.imagePackUploads.GetUntracked()[packUploadKey(request.target)] != nil {
		return
	}
	title := locales.ImagePackImport(cx)
	if request.target.ReplaceKey != nil {
		title = locales.ImagePackReplace(cx)
	}
	cx.PickFiles(core.PickFilesOptions{Title: title, Button: locales.CommonSelect(cx)}, func(files []core.File, err error) {
		if err != nil {
			a.showToast(locales.ImagePackImportFailed(cx, err.Error()))
			return
		}
		if len(files) > 0 {
			request.file = files[0]
			a.imagePackImport.Set(&request)
		}
	})
}

func prepareImagePackFile(ctx context.Context, service *matrix.Service, request *imagePackImportRequest) (*matrix.ImagePackImport, error) {
	file := request.file
	if file.Path != "" {
		if file.Temporary {
			defer os.Remove(file.Path)
		}
		return service.PrepareImagePackImport(ctx, file.Path, request.target)
	}
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "crychic-image-pack-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(src, matrix.MaxImagePackArchiveBytes+1))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return nil, err
	}
	if n > matrix.MaxImagePackArchiveBytes {
		return nil, matrix.ErrImagePackTooLarge
	}
	return service.PrepareImagePackImport(ctx, tmp.Name(), request.target)
}

func (a *App) imagePackImportDialog(cx *core.Scope) core.Node {
	request := a.imagePackImport
	staged := core.NewSignal[*matrix.ImagePackImport](cx, nil)
	busy := core.NewSignal(cx, false)
	problem := core.NewSignal(cx, "")
	var loadToken int

	closeDialog := func() {
		loadToken++
		staged.Set(nil)
		busy.Set(false)
		problem.Set("")
		request.Set(nil)
	}

	cx.Effect(func() {
		current := request.Get()
		loadToken++
		token := loadToken
		staged.Set(nil)
		problem.Set("")
		if current == nil {
			busy.Set(false)
			return
		}
		service := a.matrix
		if service == nil {
			busy.Set(false)
			problem.Set(formatMatrixError(locales.For(cx), mxerr.ErrClientUnavailable))
			return
		}
		busy.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), imagePackActionTimeout)
			defer cancel()
			plan, err := prepareImagePackFile(ctx, service, current)
			cx.Post(func() {
				if token != loadToken {
					return
				}
				busy.Set(false)
				if err != nil {
					problem.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				staged.Set(plan)
			})
		}()
	})

	title := func() string {
		if current := request.Get(); current != nil && current.target.ReplaceKey != nil {
			return locales.ImagePackReplace(cx)
		}
		return locales.ImagePackImport(cx)
	}
	confirm := func() {
		current, plan := request.Get(), staged.Get()
		if current == nil || plan == nil || busy.Get() {
			return
		}
		if a.startImagePackUpload(current, plan) {
			closeDialog()
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return request.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: title,
		Width:     uiPt(460),
		Height:    uiPt(540),
		Body: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						current, plan := request.Get(), staged.Get()
						if current == nil {
							return nil
						}
						if plan != nil {
							return a.imagePackImportPreview(cx, current.roomName, current.packName, plan.Preview())
						}
						if busy.Get() {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.2), Tint: func() core.Color { return a.roles().Accent }},
								},
							}
						}
						return core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(uiPt(16))},
							Children: []core.Node{
								a.inlineError(problem),
							},
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonDisabled(cx, title, adwButtonSuggested, func() bool { return busy.Get() || staged.Get() == nil }, confirm),
		},
	})
}

type packPreviewRowKind uint8

const (
	packPreviewHeader packPreviewRowKind = iota
	packPreviewAdded
	packPreviewReplaced
	packPreviewRemoved
)

type packPreviewRow struct {
	key       string
	kind      packPreviewRowKind
	code      string
	count     int
	before    matrix.ImagePackPreviewImage
	after     matrix.ImagePackPreviewImage
	beforeIdx int
	afterIdx  int
}

func (a *App) imagePackImportPreview(cx *core.Scope, roomName, oldName string, preview matrix.ImagePackImportPreview) core.Node {
	name := preview.Name
	if name == "" {
		name = locales.PickerPackFallback(cx)
	}
	if oldName == "" {
		oldName = preview.PreviousName
	}

	var gallery []*lightboxTarget
	addGalleryItem := func(key, caption string, pic matrix.ImagePackPreviewImage) int {
		if len(pic.Data) == 0 && pic.MXC == "" {
			return -1
		}
		idx := len(gallery)
		gallery = append(gallery, &lightboxTarget{
			Data:         pic.Data,
			DataKey:      key,
			MXC:          pic.MXC,
			MIME:         pic.MIME,
			Caption:      caption,
			IsSticker:    true,
			ReadOnly:     true,
			GalleryIndex: idx,
			Thumb:        media.Ref{MXC: pic.MXC, Use: media.Inline, Size: stickerThumbMaxEdge},
		})
		return idx
	}

	var rows []packPreviewRow
	appendSection := func(kind packPreviewRowKind, keyPrefix string, codes []string) {
		if len(codes) == 0 {
			return
		}
		rows = append(rows, packPreviewRow{key: "hdr:" + keyPrefix, kind: packPreviewHeader, code: keyPrefix, count: len(codes)})
		for _, code := range codes {
			row := packPreviewRow{
				key:       keyPrefix + ":" + code,
				kind:      kind,
				code:      code,
				beforeIdx: -1,
				afterIdx:  -1,
			}
			switch kind {
			case packPreviewAdded:
				row.after = preview.After[code]
				row.afterIdx = addGalleryItem("after:"+code, locales.StickerIncomingPreview(cx, code), row.after)
			case packPreviewReplaced:
				row.before = preview.Before[code]
				row.after = preview.After[code]
				row.beforeIdx = addGalleryItem("before:"+code, locales.StickerOriginalPreview(cx, code), row.before)
				row.afterIdx = addGalleryItem("after:"+code, locales.StickerIncomingPreview(cx, code), row.after)
			case packPreviewRemoved:
				row.before = preview.Before[code]
				row.beforeIdx = addGalleryItem("before:"+code, locales.StickerOriginalPreview(cx, code), row.before)
			}
			rows = append(rows, row)
		}
	}
	appendSection(packPreviewAdded, "added", preview.Added)
	appendSection(packPreviewReplaced, "replaced", preview.Replaced)
	appendSection(packPreviewRemoved, "removed", preview.Removed)
	for _, item := range gallery {
		item.Gallery = gallery
	}

	openGallery := func(idx int) {
		if idx < 0 || idx >= len(gallery) || a.lightbox == nil {
			return
		}
		a.lightbox.Set(gallery[idx])
	}

	summaryRows := []core.Node{
		core.View{
			Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(10)), Gap: uiPt(2)},
			Children: []core.Node{
				core.Text{Content: name, StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightBold, Color: a.roles().Text}
				}},
				a.imagePackImportText(func() string { return roomName }, true),
				core.Show{
					When: func() bool { return preview.Replace && oldName != "" },
					Then: func(cx *core.Scope) core.Node {
						return a.imagePackImportText(func() string { return locales.ImagePackReplaces(cx, oldName) }, true)
					},
				},
			},
		},
	}

	children := []core.Node{a.adwBoxedList(cx, summaryRows...)}
	if preview.Encrypted {
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(10),
					Padding:      edgesXY(uiPt(12), uiPt(9)),
					CornerRadius: uiPt(10),
					Background:   a.roles().Hover,
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.Info(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
					},
				},
				core.View{
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{a.imagePackImportText(func() string { return locales.ImagePackImportPrivacy(cx) }, true)},
				},
			},
		})
	}

	children = append(children, core.List{
		TestID:        "image-pack-import-list",
		EstimatedSize: uiPt(52),
		MaxCells:      20,
		Count:         func() int { return len(rows) },
		Key:           func(i int) any { return rows[i].key },
		RowType:       func(i int) any { return rows[i].kind },
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Row: func(cx *core.Scope, listRow core.ListRow) core.Node {
			get := func() packPreviewRow {
				i := listRow.Index()
				if i < 0 || i >= len(rows) {
					return packPreviewRow{}
				}
				return rows[i]
			}
			return a.imagePackPreviewListRow(cx, rows[listRow.Index()].kind, get, openGallery)
		},
	})

	return core.View{
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: uiPt(10)},
		Children: children,
	}
}

func (a *App) imagePackPreviewListRow(cx *core.Scope, kind packPreviewRowKind, get func() packPreviewRow, openGallery func(int)) core.Node {
	if kind == packPreviewHeader {
		return core.View{
			Style: core.Style{Padding: core.Edges{Top: uiPt(8), Bottom: uiPt(4), Left: uiPt(2)}},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						row := get()
						var name string
						switch row.code {
						case "added":
							name = locales.ImagePackAdded(cx)
						case "replaced":
							name = locales.ImagePackReplaced(cx)
						default:
							name = locales.ImagePackRemoved(cx)
						}
						return fmt.Sprintf("%s (%d)", name, row.count)
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightSemibold, Color: a.roles().TextMuted}
					},
				},
			},
		}
	}

	var thumbs []core.Node
	switch kind {
	case packPreviewAdded:
		thumbs = append(thumbs, a.imagePackPreviewThumb(
			cx,
			func() string { return locales.StickerIncomingPreview(cx, get().code) },
			func() matrix.ImagePackPreviewImage { return get().after },
			func() { openGallery(get().afterIdx) },
		))
	case packPreviewRemoved:
		thumbs = append(thumbs, a.imagePackPreviewThumb(
			cx,
			func() string { return locales.StickerOriginalPreview(cx, get().code) },
			func() matrix.ImagePackPreviewImage { return get().before },
			func() { openGallery(get().beforeIdx) },
		))
	case packPreviewReplaced:
		thumbs = append(thumbs,
			a.imagePackPreviewThumb(
				cx,
				func() string { return locales.StickerOriginalPreview(cx, get().code) },
				func() matrix.ImagePackPreviewImage { return get().before },
				func() { openGallery(get().beforeIdx) },
			),
			core.Icon{
				SVG: lucide.ArrowRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
				},
			},
			a.imagePackPreviewThumb(
				cx,
				func() string { return locales.StickerIncomingPreview(cx, get().code) },
				func() matrix.ImagePackPreviewImage { return get().after },
				func() { openGallery(get().afterIdx) },
			),
		)
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			MinHeight:  core.Pt(uiPt(52)),
			Padding:    edgesXY(uiPt(6), uiPt(4)),
			Gap:        uiPt(10),
		},
		Children: append(thumbs,
			core.Text{
				ContentFunc: func() string { return ":" + get().code + ":" },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().Text}
				},
			},
		),
	}
}

func (a *App) imagePackPreviewThumb(cx *core.Scope, label func() string, getPic func() matrix.ImagePackPreviewImage, onPress func()) core.Node {
	handle := a.trackMedia(cx, func() media.Ref {
		return media.Ref{MXC: getPic().MXC, Use: media.Inline, Size: stickerThumbMaxEdge}
	}, nil)
	svgRes := core.NewResource(cx, func() (*media.Image, bool) {
		pic := getPic()
		if len(pic.Data) == 0 || pic.MIME != "image/svg+xml" {
			return nil, false
		}
		return &media.Image{SVG: pic.Data}, true
	}, func(_ context.Context, m *media.Image, _ core.ResourceInfo) (*media.Image, error) {
		a.vectors.parse(m)
		return m, nil
	})
	placeholder := func(*core.Scope) core.Node {
		return core.Icon{SVG: lucide.Sticker(), StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(18), Color: a.roles().TextMuted} }}
	}
	return core.View{
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(label),
		Role:      core.RoleButton,
		OnPress:   func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pt(uiPt(44)),
				Height:         core.Pt(uiPt(44)),
				CornerRadius:   uiPt(8),
				Background:     a.roles().Hover,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: a.roles().Active},
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					pic := getPic()
					return len(pic.Data) > 0 && pic.MIME != "image/svg+xml"
				},
				Then: func(*core.Scope) core.Node {
					return core.Image{
						SourceFunc:   func() core.ImageSource { return core.ImageSource{Data: getPic().Data} },
						Still:        true,
						ResizeMode:   core.Contain,
						FadeDuration: imageFadeDuration(),
						Style:        core.Style{Width: core.Pt(uiPt(40)), Height: core.Pt(uiPt(40))},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							pic := getPic()
							return len(pic.Data) > 0 && pic.MIME == "image/svg+xml"
						},
						Then: func(*core.Scope) core.Node {
							return a.pictureView(func() *media.Image { m, _ := svgRes.Get(); return m }, mediaViewSpec{Fit: core.Contain, Style: core.Style{Width: core.Pt(uiPt(40)), Height: core.Pt(uiPt(40))}, Placeholder: placeholder}, nil)
						},
						Else: func(*core.Scope) core.Node {
							return handle.View(mediaViewSpec{
								Fit:         core.Contain,
								Style:       core.Style{Width: core.Pt(uiPt(40)), Height: core.Pt(uiPt(40))},
								Placeholder: placeholder,
							})
						},
					}
				},
			},
		},
	}
}

func (a *App) imagePackImportText(content func() string, muted bool) core.Node {
	return core.Text{
		ContentFunc: content,
		StyleFunc: func() core.Style {
			color := a.roles().Text
			size := uiPt(core.Points(13.5))
			if muted {
				color = a.roles().TextMuted
				size = uiPt(12.5)
			}
			return core.Style{FontSize: size, LineHeight: uiPt(19), Color: color}
		},
	}
}
