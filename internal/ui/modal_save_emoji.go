// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"time"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

type personalUsageMode uint8

const (
	personalUsageSticker personalUsageMode = iota
	personalUsageEmoji
	personalUsageBoth
)

func (a *App) saveCustomEmojiDialog(cx *core.Scope) core.Node {
	shortcode := core.NewSignal(cx, "")
	description := core.NewSignal(cx, "")
	usageMode := core.NewSignal(cx, personalUsageSticker)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	var prevTarget *saveEmojiTarget
	cx.Effect(func() {
		t := a.saveEmojiTarget.Get()
		cx.Untrack(func() {
			if prevTarget != nil && prevTarget != t && prevTarget.LocalCleanup != nil {
				prevTarget.LocalCleanup()
			}
			prevTarget = t
			if t != nil {
				shortcode.Set(t.SuggestedShortcode)
				description.Set(t.Body)
				if t.IsSticker || t.SelectableUsage {
					usageMode.Set(personalUsageSticker)
				} else {
					usageMode.Set(personalUsageEmoji)
				}
				errText.Set("")
				busy.Set(false)
			}
		})
	})

	preview := a.trackMedia(cx, func() media.Ref {
		t := a.saveEmojiTarget.Get()
		if t == nil || t.LocalPath != "" {
			return media.Ref{}
		}
		return media.Ref{MXC: t.MXC, Use: media.Inline, Size: customEmojiThumbMaxEdge}
	}, nil)

	localPreview := core.NewResource(
		cx,
		func() (string, bool) {
			t := a.saveEmojiTarget.Get()
			if t == nil || t.LocalPath == "" {
				return "", false
			}
			return t.LocalPath, true
		},
		func(_ context.Context, path string, _ core.ResourceInfo) (*media.Image, error) {
			mi, err := media.DecodeLocalMedia(path, customEmojiThumbMaxEdge)
			if err == nil && mi != nil && mi.SVG != nil {
				a.vectors.parse(mi)
			}
			return mi, err
		},
	)

	// An earlier save error is about the shortcode it was given.
	cx.Effect(func() {
		shortcode.Get()
		cx.Untrack(func() { errText.Set("") })
	})
	// shownError is the save error, else what is wrong with the shortcode
	// typed so far, so the rule shows before Save is pressed.
	shownError := func() string {
		if e := errText.Get(); e != "" {
			return e
		}
		if sc := matrix.SanitizeEmojiShortcode(shortcode.Get()); sc != "" && !matrix.ValidImagePackShortcode(sc) {
			return locales.ImagePackShortcodeInvalid(cx)
		}
		return ""
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.saveEmojiTarget.Set(nil)
		errText.Set("")
	}

	submit := func() {
		if busy.Get() {
			return
		}
		t := a.saveEmojiTarget.Get()
		if t == nil || (t.MXC == "" && t.LocalPath == "") {
			return
		}
		sc := matrix.SanitizeEmojiShortcode(shortcode.Get())
		if sc == "" {
			errText.Set(locales.ModalShortcodeEmpty(cx))
			return
		}
		if !matrix.ValidImagePackShortcode(sc) {
			return
		}
		if a.matrix == nil {
			errText.Set(locales.ModalNotConnected(cx))
			return
		}
		busy.Set(true)
		errText.Set("")
		mode := usageMode.Get()
		var usages []string
		switch mode {
		case personalUsageSticker:
			usages = []string{matrix.ImagePackUsageSticker}
		case personalUsageBoth:
			usages = []string{matrix.ImagePackUsageSticker, matrix.ImagePackUsageEmoticon}
		default:
			usages = []string{matrix.ImagePackUsageEmoticon}
		}
		mxc := t.MXC
		localPath, filename, mimeHint, body := t.LocalPath, t.Filename, t.MIME, strings.TrimSpace(description.Get())
		var info map[string]any
		if localPath == "" && mode != personalUsageEmoji {
			info = make(map[string]any)
			if t.Animated != nil {
				info["is_animated"] = *t.Animated
			}
			if t.MIME != "" {
				info["mimetype"] = t.MIME
			}
			if t.Width > 0 {
				info["w"] = t.Width
			}
			if t.Height > 0 {
				info["h"] = t.Height
			}
			if t.Size > 0 {
				info["size"] = t.Size
			}
		}
		service := a.matrix
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var err error
			if localPath != "" {
				err = service.SavePersonalImageFile(ctx, sc, localPath, filename, mimeHint, usages, body)
			} else {
				err = service.SavePersonalImage(ctx, sc, mxc, usages, info, body)
			}

			cx.Post(func() {
				if a.saveEmojiTarget.Get() != t {
					return
				}
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.saveEmojiTarget.Set(nil)
				switch mode {
				case personalUsageSticker:
					a.showToast(locales.ModalSavedStickerPack(cx))
				case personalUsageBoth:
					a.showToast(locales.ModalSavedPersonalPack(cx, sc))
				default:
					a.showToast(locales.ModalSavedEmojiPack(cx, sc))
				}
			})
		}()
	}

	placeholder := func(*core.Scope) core.Node {
		return core.Icon{
			SVG: lucide.Image(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(18), Color: a.roles().TextSecondary}
			},
		}
	}
	localPic := a.pictureView(
		func() *media.Image {
			if mi, ok := localPreview.Get(); ok {
				return mi
			}
			return nil
		},
		mediaViewSpec{
			Fit:   core.Contain,
			Style: core.Style{Width: core.Pt(uiPt(30)), Height: core.Pt(uiPt(30))},
		},
		func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return localPreview.Err() != nil && !localPreview.Loading() },
				Then: a.mediaFailedIcon(uiPt(18)),
				Else: placeholder,
			}
		},
	)
	remotePic := preview.View(mediaViewSpec{
		Fit:         core.Contain,
		Style:       core.Style{Width: core.Pt(uiPt(30)), Height: core.Pt(uiPt(30))},
		Failed:      a.mediaFailedIcon(uiPt(18)),
		Placeholder: placeholder,
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.saveEmojiTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ReactionSavePersonalPack(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12)},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(12),
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(uiPt(40)),
										Height:         core.Pt(uiPt(40)),
										CornerRadius:   uiPt(10),
										Background:     a.roles().Fill,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									}
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { t := a.saveEmojiTarget.Get(); return t != nil && t.LocalPath != "" },
										Then: func(*core.Scope) core.Node { return localPic },
										Else: func(*core.Scope) core.Node { return remotePic },
									},
								},
							},
							core.Text{
								ContentFunc: func() string {
									if t := a.saveEmojiTarget.Get(); t != nil && t.SelectableUsage {
										return locales.ModalSavePersonalDesc(cx)
									}
									return locales.ModalSaveEmojiDesc(cx)
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   uiPt(13),
										Color:      a.roles().TextMuted,
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool { t := a.saveEmojiTarget.Get(); return t != nil && t.SelectableUsage },
						Then: func(cx *core.Scope) core.Node {
							return a.adwToggleGroup(cx,
								adwToggleOption{
									LabelFunc: func() string { return locales.ModalSaveUsageSticker(cx) },
									Active:    func() bool { return usageMode.Get() == personalUsageSticker },
									OnPress:   func() { usageMode.Set(personalUsageSticker) },
								},
								adwToggleOption{
									LabelFunc: func() string { return locales.ModalSaveUsageEmoji(cx) },
									Active:    func() bool { return usageMode.Get() == personalUsageEmoji },
									OnPress:   func() { usageMode.Set(personalUsageEmoji) },
								},
								adwToggleOption{
									LabelFunc: func() string { return locales.ModalSaveUsageBoth(cx) },
									Active:    func() bool { return usageMode.Get() == personalUsageBoth },
									OnPress:   func() { usageMode.Set(personalUsageBoth) },
								},
							)
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModalShortcodeLabel(cx) }, nil, shortcode, false, submit),
						a.adwEntryRowFunc(cx, func() string { return locales.ModalDescriptionLabel(cx) }, nil, description, false, submit),
					),
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Show{
								When: func() bool { return shownError() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: shownError,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.roles().Danger, FontSize: uiPt(12.5)}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string { return locales.ModalSave(cx) }, adwButtonSuggested, nil, busy.Get, submit),
		},
	})
}
