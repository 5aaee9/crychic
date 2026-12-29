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

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/theme"
)

type personalUsageMode uint8

const (
	personalUsageSticker personalUsageMode = iota
	personalUsageEmoji
	personalUsageBoth
)

func (a *App) openSaveCustomEmojiDialog(initial *saveEmojiTarget) {
	if initial == nil {
		return
	}
	presentActionPopup(a, "save-emoji", initial, func(ctl *actionPopupCtl[*saveEmojiTarget]) actionPopupSpec {
		cx := ctl.Cx
		initMode := personalUsageEmoji
		if initial.IsSticker || initial.SelectableUsage {
			initMode = personalUsageSticker
		}
		shortcode := core.NewSignal(cx, initial.SuggestedShortcode)
		description := core.NewSignal(cx, initial.Body)
		usageMode := core.NewSignal(cx, initMode)

		if initial.LocalCleanup != nil {
			cx.Cleanup(initial.LocalCleanup)
		}

		preview := a.trackMedia(cx, func() media.Ref {
			t := ctl.Target()
			if t.LocalPath != "" {
				return media.Ref{}
			}
			return media.Ref{MXC: t.MXC, Use: media.Inline, Size: customEmojiThumbMaxEdge}
		}, nil)

		localPreview := core.NewResource(
			cx,
			func() (string, bool) {
				t := ctl.Target()
				if t.LocalPath == "" {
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
			cx.Untrack(func() { ctl.ErrText.Set("") })
		})
		// shownError is the save error, else what is wrong with the shortcode
		// typed so far, so the rule shows before Save is pressed.
		shownError := func() string {
			if e := ctl.ErrText.Get(); e != "" {
				return e
			}
			if sc := matrix.SanitizeEmojiShortcode(shortcode.Get()); sc != "" && !matrix.ValidImagePackShortcode(sc) {
				return locales.ImagePackShortcodeInvalid(cx)
			}
			return ""
		}

		placeholder := func(*core.Scope) core.Node {
			return core.Icon{SVG: lucide.Image(), Style: core.Style{FontSize: uiPt(18), Color: theme.ColorTextSecondary}}
		}
		localPic := a.pictureView(
			func() *media.Image {
				if mi, ok := localPreview.Get(); ok {
					return mi
				}
				return nil
			},
			mediaViewSpec{Fit: core.Contain, Style: core.Style{Width: core.Pt(uiPt(30)), Height: core.Pt(uiPt(30))}},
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

		return actionPopupSpec{
			Title:    func() string { return locales.ReactionSavePersonalPack(cx) },
			Width:    uiPt(380),
			Gap:      uiPt(12),
			OwnError: true,
			Timeout:  30 * time.Second,
			Body: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(12)},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Width: core.Pt(uiPt(40)), Height: core.Pt(uiPt(40)), CornerRadius: uiPt(10),
								Background: theme.ColorFill, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink,
							},
							Children: []core.Node{
								core.Show{
									When: func() bool { return ctl.Target().LocalPath != "" },
									Then: func(*core.Scope) core.Node { return localPic },
									Else: func(*core.Scope) core.Node { return remotePic },
								},
							},
						},
						core.Text{
							ContentFunc: func() string {
								if ctl.Target().SelectableUsage {
									return locales.ModalSavePersonalDesc(cx)
								}
								return locales.ModalSaveEmojiDesc(cx)
							},
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), Color: theme.ColorTextMuted},
						},
					},
				},
				core.Show{
					When: func() bool { return ctl.Target().SelectableUsage },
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
					a.adwEntryRowFunc(cx, func() string { return locales.ModalShortcodeLabel(cx) }, nil, shortcode, false, ctl.Submit),
					a.adwEntryRowFunc(cx, func() string { return locales.ModalDescriptionLabel(cx) }, nil, description, false, ctl.Submit),
				),
				core.View{
					Style: core.Style{MinHeight: core.Pt(uiPt(18))},
					Children: []core.Node{
						core.Show{
							When: func() bool { return shownError() != "" },
							Then: func(*core.Scope) core.Node {
								return core.Text{ContentFunc: shownError, Style: core.Style{Color: theme.ColorDanger, FontSize: uiPt(12.5)}}
							},
						},
					},
				},
			},
			ConfirmLabel: func() string { return locales.ModalSave(cx) },
			ConfirmStyle: adwButtonSuggested,
			Prepare: func() (func(context.Context) error, func()) {
				t := ctl.Target()
				if t.MXC == "" && t.LocalPath == "" {
					return nil, nil
				}
				sc := matrix.SanitizeEmojiShortcode(shortcode.Get())
				if sc == "" {
					ctl.ErrText.Set(locales.ModalShortcodeEmpty(cx))
					return nil, nil
				}
				if !matrix.ValidImagePackShortcode(sc) {
					return nil, nil
				}
				service := a.matrix
				if service == nil {
					ctl.ErrText.Set(locales.ModalNotConnected(cx))
					return nil, nil
				}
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
				mxc, localPath, filename, mimeHint, body := t.MXC, t.LocalPath, t.Filename, t.MIME, strings.TrimSpace(description.Get())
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
				return func(ctx context.Context) error {
						if localPath != "" {
							return service.SavePersonalImageFile(ctx, sc, localPath, filename, mimeHint, usages, body)
						}
						return service.SavePersonalImage(ctx, sc, mxc, usages, info, body)
					}, func() {
						switch mode {
						case personalUsageSticker:
							a.showToast(locales.ModalSavedStickerPack(cx))
						case personalUsageBoth:
							a.showToast(locales.ModalSavedPersonalPack(cx, sc))
						default:
							a.showToast(locales.ModalSavedEmojiPack(cx, sc))
						}
					}
			},
		}
	})
}
