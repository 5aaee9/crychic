// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
)

type galleryMode uint8

const (
	galleryOff galleryMode = iota
	gallerySelected
	gallerySending
)

// accountTarget keys a composer's draft, uploads and gallery choice.
type accountTarget struct {
	accountID string
	composerTarget
}

// accountTargetOf is target in the active account.
func (a *App) accountTargetOf(target composerTarget) accountTarget {
	return accountTarget{accountID: a.trackedAccountKey(), composerTarget: target}
}

func (a *App) galleryMode(target composerTarget) galleryMode {
	return a.galleryModes.Get(a.accountTargetOf(target))
}

func (a *App) setGalleryMode(target composerTarget, mode galleryMode) {
	a.galleryModes.Set(a.accountTargetOf(target), mode)
}

func (a *App) sendComposerGallery(cx *core.Scope, cs *composerState, target composerTarget, sender composerSender, gallery matrix.Gallery, onSent func(id.RoomID)) {
	workspace := a.accountWorkspace
	svc := a.matrix
	draft := cs.draft.Get()
	lastInput := a.activity.last.Load()
	key := a.accountTargetOf(target)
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
			a.consumeAccountUploads(key, gallery.Items)
			a.recordComposerSend(target.Room, !gallery.Caption.IsBlank(), len(gallery.Items), gallery.Formatted)
			recordSentDraftEmoji(svc, target.Room, gallery.Caption, gallery.Formatted)
			if workspace != a.accountWorkspace || a.composerTargetOf(cs) != target {
				if a.composerDrafts.GetUntracked(key).Equal(draft) {
					a.composerDrafts.Set(key, mxrich.Draft{})
				}
				return
			}
			if cs.editing.Get() != nil || !cs.draft.Get().Equal(draft) {
				return
			}
			cs.clearDraftTranslation()
			cs.clearDraft()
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
