// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"maps"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type imagePackUploadKey struct {
	room    id.RoomID
	key     string
	replace bool
}

func packUploadKey(t matrix.ImagePackImportTarget) imagePackUploadKey {
	if t.ReplaceKey == nil {
		return imagePackUploadKey{room: t.RoomID}
	}
	return imagePackUploadKey{t.RoomID, *t.ReplaceKey, true}
}

type imagePackUpload struct {
	progress matrix.ImagePackUploadProgress
}

func (a *App) setImagePackUpload(key imagePackUploadKey, upload *imagePackUpload) {
	current := maps.Clone(a.imagePackUploads.GetUntracked())
	if current == nil {
		current = make(map[imagePackUploadKey]*imagePackUpload)
	}
	if upload == nil {
		delete(current, key)
	} else {
		current[key] = upload
	}
	a.imagePackUploads.Set(current)
}

func (a *App) startImagePackUpload(request *imagePackImportRequest, plan *matrix.ImagePackImport) bool {
	service := a.matrix
	if service == nil {
		return false
	}
	key := packUploadKey(request.target)
	if a.imagePackUploads.GetUntracked()[key] != nil {
		return false
	}
	a.setImagePackUpload(key, &imagePackUpload{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), imagePackImportTimeout)
		defer cancel()
		_, err := service.ImportImagePackWithProgress(ctx, plan, func(p matrix.ImagePackUploadProgress) {
			a.postToRoot(func(*core.Scope) {
				if a.matrix == service {
					a.setImagePackUpload(key, &imagePackUpload{progress: p})
				}
			})
		})
		a.postToRoot(func(cx *core.Scope) {
			if a.matrix != service {
				return
			}
			a.setImagePackUpload(key, nil)
			if err != nil {
				a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
				return
			}
			a.showToast(locales.ImagePackImported(cx))
		})
	}()
	return true
}

func (a *App) imagePackUploadIndicator(cx *core.Scope, target matrix.ImagePackImportTarget, fallback func(*core.Scope) core.Node) core.Node {
	key := packUploadKey(target)
	current := func() *imagePackUpload { return a.imagePackUploads.Get()[key] }
	return core.Show{
		When: func() bool { return current() != nil },
		Else: fallback,
		Then: func(cx *core.Scope) core.Node {
			progress := func() float32 {
				if task := current(); task != nil && task.progress.Total > 0 {
					return min(100, 100*float32(task.progress.Sent)/float32(task.progress.Total))
				}
				return 0
			}
			label := func() string {
				if task := current(); task != nil {
					if task.progress.Publishing {
						return locales.StickerPublishing(cx)
					}
					return locales.StickerUploadProgress(cx, fmt.Sprintf("%.0f", progress()))
				}
				return ""
			}
			return core.View{
				LabelFunc: label,
				Tooltip:   a.tooltipFunc(label),
				Style:     core.Style{Width: core.Pt(uiPt(32)), Height: core.Pt(uiPt(32)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
				Children: []core.Node{
					nsui.ProgressRing{
						Size:          uiPt(18),
						LineWidth:     uiPt(2),
						Value:         progress,
						Indeterminate: func() bool { task := current(); return task != nil && task.progress.Publishing },
						Tint:          func() core.Color { return a.roles().Accent },
					},
				},
			}
		},
	}
}
