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

// accountTarget is a composer target of one account.
type accountTarget struct {
	accountID string
	composerTarget
}

func (a *App) galleryKey(target composerTarget) accountTarget {
	return accountTarget{accountID: a.activeAccountKey(), composerTarget: target}
}

func (a *App) galleryMode(target composerTarget) galleryMode {
	return a.galleryModes.Get(a.galleryKey(target))
}

func (a *App) setGalleryMode(target composerTarget, mode galleryMode) {
	a.galleryModes.Set(a.galleryKey(target), mode)
}

func (a *App) sendComposerGallery(cx *core.Scope, cs *composerState, target composerTarget, sender composerSender, gallery matrix.Gallery, onSent func(id.RoomID)) {
	workspace := a.accountWorkspace
	svc := a.matrix
	draft := cs.text.Get()
	lastInput := a.activity.last.Load()
	key := a.galleryKey(target)
	a.galleryModes.Set(key, gallerySending)
	go func() {
		err := sender.SendGallery(context.Background(), target.Room, gallery)
		// The originating room or thread view may already have closed.
		a.postToRoot(func(root *core.Scope) {
			if err != nil {
				if workspace != a.accountWorkspace {
					a.galleryModes.Set(key, gallerySelected)
					return
				}
				mode := galleryOff
				if len(a.roomUploadIDs(target)) >= 2 {
					mode = gallerySelected
				}
				a.galleryModes.Set(key, mode)
				a.showErrorToast(err, locales.ChatSendFailed(root, formatMatrixError(locales.For(root), err)))
				return
			}
			a.galleryModes.Set(key, galleryOff)
			a.consumeUploads(target, gallery.Items)
			a.recordComposerSend(target.Room, gallery.Caption, len(gallery.Items), gallery.Formatted)
			recordSentTextEmoji(svc, target.Room, gallery.Caption, gallery.Formatted)
			if workspace != a.accountWorkspace || a.composerTargetOf(cs) != target {
				if cs.isMain() {
					if workspace.drafts[target.Room] == draft {
						delete(workspace.drafts, target.Room)
					}
				} else if workspace.threadDrafts[target] == draft {
					delete(workspace.threadDrafts, target)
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
