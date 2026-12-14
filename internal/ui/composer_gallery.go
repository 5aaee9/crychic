// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type galleryMode uint8

const (
	galleryOff galleryMode = iota
	gallerySelected
	gallerySending
)

func (a *App) galleryMode(target composerTarget) galleryMode {
	_ = a.ulRev.Get()
	return a.galleryModes[target]
}

func (a *App) setGalleryMode(target composerTarget, mode galleryMode) {
	if mode == galleryOff {
		delete(a.galleryModes, target)
	} else {
		a.galleryModes[target] = mode
	}
	a.ulRev.Update(func(rev uint64) uint64 { return rev + 1 })
}

func (a *App) sendComposerGallery(cx *core.Scope, cs *composerState, target composerTarget, sender composerSender, gallery matrix.Gallery, onSent func(id.RoomID)) {
	draft := cs.text.Get()
	lastInput := a.activity.last.Load()
	a.setGalleryMode(target, gallerySending)
	go func() {
		err := sender.SendGallery(context.Background(), target.Room, gallery)
		// The originating room or thread view may already have closed.
		a.postToRoot(func(root *core.Scope) {
			if err != nil {
				mode := galleryOff
				if len(a.roomUploadIDs(target)) >= 2 {
					mode = gallerySelected
				}
				a.setGalleryMode(target, mode)
				a.showToast(locales.ChatSendFailed(root, formatMatrixError(locales.For(root), err)))
				return
			}
			a.setGalleryMode(target, galleryOff)
			a.consumeUploads(target, gallery.Items)
			a.recordComposerSend(target.Room, gallery.Caption, len(gallery.Items), gallery.Formatted)
			a.recordSentTextEmoji(target.Room, gallery.Caption, gallery.Formatted)
			if a.composerTargetOf(cs) != target {
				if cs.isMain() {
					if a.drafts[target.Room] == draft {
						delete(a.drafts, target.Room)
					}
				} else if a.threadDrafts[target] == draft {
					delete(a.threadDrafts, target)
				}
				return
			}
			if cs.editing.Get() != nil || cs.text.Get() != draft {
				return
			}
			cs.clearDraftTranslation()
			cs.text.Set("")
			cs.dismissedPreview.Set("")
			if cs.replyTo.Get() == gallery.Relation.ReplyTo {
				cs.replyTo.Set(nil)
			}
			if !cx.Disposed() && a.activity.last.Load() == lastInput {
				onSent(target.Room)
			}
		})
	}()
}
