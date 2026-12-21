// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) unsentMenuEntries(msgAt func() *state.Message) []messageMenuEntry {
	return []messageMenuEntry{
		menuItemEntry(messageMenuAction{
			ID: "retry-send", Icon: lucide.RotateCw, Label: locales.MsgRetrySend,
			When:     func() bool { m := msgAt(); return m != nil && m.SendError != "" && m.TransactionID != "" },
			OnSelect: func(*core.Scope) { a.retryFailedMessage(msgAt()) },
		}),
		menuItemEntry(messageMenuAction{
			ID: "cancel-send", Icon: lucide.X, Label: locales.MsgCancelSend, Destructive: true,
			When:     func() bool { return canCancelSending(msgAt()) },
			OnSelect: func(*core.Scope) { a.cancelSending(msgAt()) },
		}),
	}
}

func (a *App) retryFailedMessage(m *state.Message) {
	if m == nil || m.SendError == "" || m.TransactionID == "" || a.matrix == nil {
		return
	}
	roomID, txnID := m.RoomID, m.TransactionID
	op := resendOp(m.EventID)
	if a.messageOpRunning(op) {
		return
	}
	end := a.beginMessageOp(op)
	svc := a.matrix
	go func() {
		err := svc.ResendMessage(context.Background(), roomID, txnID)
		a.postToRoot(func(rootCx *core.Scope) {
			if svc != a.matrix {
				return
			}
			end()
			if err != nil {
				a.showErrorToast(err, locales.MsgRetryFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
			}
		})
	}()
}

func canRerequestKey(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.DecryptionError != "" && m.MegolmSessionID != "" && m.RoomID != "" && m.Sender != ""
}

func (a *App) rerequestKeyMenuEntry(msgAt func() *state.Message) messageMenuEntry {
	return menuItemEntry(messageMenuAction{
		ID: "rerequest-key", Icon: lucide.RotateCw, Label: locales.MsgRerequestKey,
		When:     func() bool { m := msgAt(); return canRerequestKey(m) && a.previewFor(m.RoomID) == nil },
		OnSelect: func(*core.Scope) { a.rerequestMessageKey(msgAt()) },
	})
}

func (a *App) rerequestMessageKey(m *state.Message) {
	if !canRerequestKey(m) || (a.matrix == nil && a.rerequestSessionFn == nil) {
		return
	}
	roomID, sessionID, sender := m.RoomID, m.MegolmSessionID, m.Sender
	op := rerequestKeyOp(m.EventID)
	if a.messageOpRunning(op) {
		return
	}
	end := a.beginMessageOp(op)
	svc := a.matrix
	go func() {
		err := a.rerequestSession(context.Background(), svc, roomID, sessionID, sender)
		a.postToRoot(func(rootCx *core.Scope) {
			if svc != a.matrix {
				return
			}
			end()
			if err != nil {
				a.showErrorToast(err, locales.MsgRerequestKeyFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				return
			}
			a.showToast(locales.MsgKeyRerequested(rootCx))
		})
	}()
}

func canCancelSending(m *state.Message) bool {
	return m != nil && m.IsPending && m.TransactionID != ""
}

func (a *App) cancelSending(m *state.Message) {
	if !canCancelSending(m) || a.matrix == nil {
		return
	}
	txnID := m.TransactionID
	svc := a.matrix
	go func() {
		if err := svc.CancelSending(context.Background(), txnID); err != nil {
			a.postToRoot(func(rootCx *core.Scope) {
				if svc != a.matrix {
					return
				}
				a.showErrorToast(err, locales.MsgCancelFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
			})
		}
	}()
}

func (a *App) linkMenuEntry(link func() string) messageMenuEntry {
	return menuSplitEntry(messageMenuAction{
		ID: "open-link", Icon: lucide.ExternalLink,
		Label: func(cx *core.Scope) string { return formatLinkMenuOpenLabel(locales.For(cx), link()) },
		When:  func() bool { return isSafeExternalURL(link()) },
		OnSelect: func(cx *core.Scope) {
			if url := link(); isSafeExternalURL(url) {
				cx.OpenURL(url, nil)
			}
		},
	}, messageMenuAction{
		ID: "copy-link", Icon: lucide.Copy, Label: locales.MsgCopyLink,
		When: func() bool { return link() != "" },
		OnSelect: func(cx *core.Scope) {
			if url := link(); url != "" {
				cx.SetClipboard(url)
				a.showToast(locales.MsgCopiedLink(cx))
			}
		},
	})
}

func (a *App) jumpMenuAction(target messageMenuTarget) messageMenuAction {
	return messageMenuAction{
		ID: "jump", Icon: lucide.ArrowUpRight, Label: locales.MsgJumpToMessage,
		When: func() bool { m := target.Message(); return m != nil && m.EventID != "" },
		OnSelect: func(cx *core.Scope) {
			if target.OnJumpToMessage != nil {
				target.OnJumpToMessage(cx)
				return
			}
			m := target.Message()
			if m == nil || m.EventID == "" {
				return
			}
			var from id.EventID
			if target.ReplyFromEventID != nil {
				from = target.ReplyFromEventID()
			}
			a.jumpToMessageFrom(m.RoomID, m.EventID, from)
		},
	}
}

func (a *App) interactionMenuEntries(target messageMenuTarget) []messageMenuEntry {
	msgAt := target.Message
	snippet := target.Kind == messageMenuReplySnippet
	composer := func(m *state.Message) *composerState {
		if snippet {
			return a.composerForMessage(m)
		}
		if target.InThread {
			return a.threadComposer
		}
		return a.composer
	}
	var entries []messageMenuEntry
	if snippet {
		entries = append(entries, menuItemEntry(a.jumpMenuAction(target)))
	}
	reply := messageMenuAction{
		ID: "reply", Icon: lucide.Reply, Label: locales.MsgReply,
		When: func() bool {
			m := msgAt()
			return m == nil || !a.isReadOnlyRoom(m.RoomID)
		},
		OnSelect: func(*core.Scope) { m := msgAt(); a.startReplyToMessage(composer(m), m) },
	}
	thread := messageMenuAction{
		ID: "reply-in-thread", Icon: lucide.MessageSquareText, Label: locales.MsgReplyInThread,
		When: func() bool {
			m := msgAt()
			return !snippet && !target.InThread && isRealPersistableEvent(m) && m.ThreadRoot == "" && !m.IsRedacted && !a.isReadOnlyRoom(m.RoomID)
		},
		OnSelect: func(*core.Scope) {
			if m := msgAt(); m != nil {
				a.openThread(m.RoomID, m.EventID)
			}
		},
	}
	forward := messageMenuAction{
		ID: "forward", Icon: lucide.Forward, Label: locales.MsgForward,
		When:     func() bool { return !snippet && canForwardMessage(msgAt()) },
		OnSelect: func(*core.Scope) { a.openForward(msgAt()) },
	}
	selectMessage := messageMenuAction{
		ID: "select", Icon: lucide.CircleCheck, Label: locales.MsgSelect,
		When: func() bool { m := msgAt(); return !snippet && !target.InThread && m != nil && m.EventID != "" },
		OnSelect: func(cx *core.Scope) {
			if m := msgAt(); m != nil && m.EventID != "" {
				a.startMessageSelection(cx, m.EventID)
			}
		},
	}
	edit := messageMenuAction{
		ID: "edit", Icon: lucide.Pencil, Label: locales.MsgEdit,
		When: func() bool {
			return (!snippet || target.ReplyTargetFull != nil && target.ReplyTargetFull()) && a.canEditMessage(msgAt())
		},
		OnSelect: func(*core.Scope) { m := msgAt(); a.startEditMessage(composer(m), m) },
	}
	return append(entries, menuSplitEntry(reply, thread), menuSplitEntry(forward, selectMessage), menuItemEntry(edit))
}

func (a *App) moreMenuEntry(target messageMenuTarget) messageMenuEntry {
	msgAt := target.Message
	pinned := func() bool { m := msgAt(); return m != nil && a.isMessagePinned(m.RoomID, m.EventID) }
	return menuSubmenuEntry("more", lucide.Ellipsis, locales.MsgMenuMore,
		messageMenuAction{
			ID: "copy-message-link", Icon: lucide.Link, Label: locales.MsgCopyMessageLink,
			When: func() bool {
				m := msgAt()
				return m != nil && a.matrix.MessageLink(m.RoomID, m.EventID, m.Sender) != ""
			},
			OnSelect: func(cx *core.Scope) {
				if m := msgAt(); m != nil {
					if link := a.matrix.MessageLink(m.RoomID, m.EventID, m.Sender); link != "" {
						cx.SetClipboard(link)
						a.showToast(locales.MsgCopiedMessageLink(cx))
					}
				}
			},
		},
		messageMenuAction{
			ID: "pin", Icon: func() *core.SVG {
				if pinned() {
					return lucide.PinOff()
				}
				return lucide.Pin()
			},
			Label: func(cx *core.Scope) string {
				if pinned() {
					return locales.MsgUnpin(cx)
				}
				return locales.MsgPin(cx)
			},
			When: func() bool {
				m := msgAt()
				return target.Kind != messageMenuReplySnippet && m != nil && !m.IsRedacted && !m.IsPending && m.EventID != "" && !a.isReadOnlyRoom(m.RoomID) && a.canPinInRoom(m.RoomID)
			},
			OnSelect: func(*core.Scope) {
				if m := msgAt(); m != nil {
					a.togglePinMessage(m.RoomID, m.EventID)
				}
			},
		},
		messageMenuAction{
			ID: "properties", Icon: lucide.Info, Label: locales.MsgProperties,
			When: func() bool {
				m := msgAt()
				return a.canShowProperties() && m != nil && m.EventID != "" && a.previewFor(m.RoomID) == nil
			},
			OnSelect: func(*core.Scope) { a.openMessageProperties(msgAt()) },
		},
		messageMenuAction{
			ID: "report", Icon: lucide.Flag, Label: locales.ReportMessage,
			When:     func() bool { m := msgAt(); return (m == nil || !a.isReadOnlyRoom(m.RoomID)) && a.canReportMessage(m) },
			OnSelect: func(*core.Scope) { a.openReportMessage(msgAt()) },
		})
}

func (a *App) copyTextMenuAction(target messageMenuTarget) messageMenuAction {
	snippet := target.Kind == messageMenuReplySnippet
	return messageMenuAction{
		ID: "copy-text", Icon: lucide.Copy, Label: locales.MsgCopyText,
		When: func() bool {
			m := target.Message()
			return m != nil && m.Body != "" && (snippet || showMessageBodyText(m))
		},
		OnSelect: func(cx *core.Scope) {
			if !snippet && target.SelectedText != nil {
				if selection := target.SelectedText(); selection != "" {
					cx.SetClipboard(selection)
					a.showToast(locales.MsgCopied(cx))
					return
				}
			}
			if !snippet && target.ActiveReplacement != nil {
				if replacement, ok := target.ActiveReplacement(); ok {
					cx.SetClipboard(translatedPlainText(replacement.Text, replacement.Format))
					a.showToast(locales.MsgCopiedMessage(cx))
					return
				}
			}
			if m := target.Message(); m != nil && m.Body != "" {
				text := m.Body
				if snippet {
					text = localizePreviewText(locales.For(cx), text)
				}
				cx.SetClipboard(text)
				a.showToast(locales.MsgCopiedMessage(cx))
			}
		},
	}
}

func (a *App) locationMenuEntry(msgAt func() *state.Message) messageMenuEntry {
	valid := func() bool { return isLocationMessage(msgAt()) }
	return menuSplitEntry(messageMenuAction{
		ID: "open-map", Icon: lucide.ExternalLink, Label: locales.MsgLocationOpenMap, When: valid,
		OnSelect: func(cx *core.Scope) {
			if m := msgAt(); isLocationMessage(m) {
				cx.OpenURL(locationMapURL(m.Location), nil)
			}
		},
	}, messageMenuAction{
		ID: "copy-coordinates", Icon: lucide.Copy, Label: locales.MsgLocationCopyCoordinates, When: valid,
		OnSelect: func(cx *core.Scope) {
			if m := msgAt(); isLocationMessage(m) {
				if coords := formatCoordinates(m.Location); coords != "" {
					cx.SetClipboard(coords)
					a.showToast(locales.MsgLocationCopiedCoordinates(cx))
				}
			}
		},
	})
}

func (a *App) mediaMenuEntries(target messageMenuTarget) []messageMenuEntry {
	mediaAt := target.Media
	if mediaAt == nil {
		mediaAt = target.Message
	}
	pane := target.Kind == messageMenuAttachmentPane
	file := target.Kind == messageMenuFile || pane && isAttachmentMessage(mediaAt())
	sticker := target.Kind == messageMenuSticker
	download, saveAs, open, share := a.attachmentMenuActions(mediaAt)
	filename := func() string {
		if m := mediaAt(); m != nil {
			return cmp.Or(m.MediaFilename, m.Body)
		}
		return ""
	}
	copyName := messageMenuAction{
		ID: "copy-filename", Icon: lucide.Copy, Label: locales.AttachCopyFileName,
		When: func() bool { return filename() != "" },
		OnSelect: func(cx *core.Scope) {
			if name := filename(); name != "" {
				cx.SetClipboard(name)
				a.showToast(locales.AttachCopiedFileName(cx))
			}
		},
	}
	if file {
		importScheme := messageMenuAction{
			ID: "import-scheme", Icon: lucide.Palette, Label: locales.AppearanceImportSchemeAction,
			When:     func() bool { return isSchemeAttachment(mediaAt()) },
			OnSelect: func(cx *core.Scope) { a.importSchemeFromMessage(cx, mediaAt()) },
		}
		entries := []messageMenuEntry{
			menuSplitEntry(download, copyName),
			menuItemEntry(importScheme),
			menuSubmenuEntry("attachment", lucide.Paperclip, locales.MsgAttachmentTitle, saveAs, share, open),
		}
		if !pane {
			entries = append(entries, menuItemEntry(a.captionMenuAction(target)))
		}
		return entries
	}
	copyImage := messageMenuAction{
		ID: "copy-image", Icon: lucide.Copy, Label: locales.AttachCopyImage,
		When:     func() bool { return isImageMessage(mediaAt()) },
		OnSelect: func(cx *core.Scope) { a.copyImageFromMessage(cx, mediaAt()) },
	}
	view := messageMenuAction{
		ID: "view-media", Icon: func() *core.SVG {
			if isVideoMessage(mediaAt()) {
				return lucide.Play()
			}
			return lucide.Maximize2()
		},
		Label: func(cx *core.Scope) string {
			switch {
			case sticker:
				return locales.MsgViewSticker(cx)
			case isVideoMessage(mediaAt()):
				return locales.AttachPlayVideo(cx)
			default:
				return locales.AttachViewImage(cx)
			}
		},
		When: func() bool { m := mediaAt(); return isVideoMessage(m) || isImageMessage(m) },
		OnSelect: func(*core.Scope) {
			if target.OpenLightbox != nil {
				target.OpenLightbox()
				return
			}
			if m := mediaAt(); isVideoMessage(m) || isImageMessage(m) {
				a.lightbox.Set(lightboxTargetFromMessage(m))
			}
		},
	}
	entries := []messageMenuEntry{menuSplitEntry(copyImage, download)}
	items := []messageMenuAction{view, saveAs, share, open}
	if sticker {
		entries = append(entries, a.stickerPackMenuEntry(mediaAt, target.StickerDetails))
	} else {
		items = append(items, copyName)
		if !pane {
			items = append(items, a.captionMenuAction(target))
		}
	}
	return append(entries, menuSubmenuEntry("media", lucide.Image, locales.AttachTabMedia, items...))
}

func (a *App) captionMenuAction(target messageMenuTarget) messageMenuAction {
	// A gallery item's caption is independent of its parent event's translation.
	if target.Media != nil {
		target = messageMenuTarget{Message: target.Media}
	}
	return a.copyTextMenuAction(target)
}

func (a *App) stickerPackMenuEntry(msgAt func() *state.Message, details func() matrix.ReactionDetails) messageMenuEntry {
	if details == nil {
		details = func() matrix.ReactionDetails { return matrix.ReactionDetails{} }
	}
	hasPack := func() bool {
		m := msgAt()
		pack := details().SourcePack
		return m != nil && m.IsSticker && pack != nil && pack.RoomID != ""
	}
	return menuSubmenuEntry("sticker-pack", lucide.Layers, locales.MsgMenuStickerPack,
		messageMenuAction{
			ID: "save-sticker", Icon: lucide.Plus, Label: locales.ReactionSavePersonalPack,
			When: func() bool { m := msgAt(); return m != nil && m.IsSticker && m.MediaMXC != "" && !details().InPersonal },
			OnSelect: func(*core.Scope) {
				m := msgAt()
				if m == nil || m.MediaMXC == "" {
					return
				}
				suggested := ""
				if d := details(); d.SourcePack != nil && d.SourcePack.Shortcode != "" {
					suggested = d.SourcePack.Shortcode
				} else if b := strings.TrimSpace(m.Body); b != "" && !strings.Contains(b, "://") {
					suggested = matrix.SanitizeEmojiShortcode(b)
				}
				a.saveEmojiTarget.Set(&saveEmojiTarget{
					MXC:                m.MediaMXC,
					SuggestedShortcode: suggested,
					Body:               m.Body,
					Animated:           m.MediaAnimated,
					IsSticker:          true,
					MIME:               m.MediaMime,
					Width:              m.MediaWidth,
					Height:             m.MediaHeight,
					Size:               m.MediaSize,
				})
			},
		},
		messageMenuAction{
			ID: "subscribe-pack", Icon: lucide.Layers, Label: locales.ReactionAddPack,
			When: func() bool { return hasPack() && !details().Subscribed },
			OnSelect: func(cx *core.Scope) {
				d := details()
				if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
					return
				}
				ref := *d.SourcePack
				a.showToast(locales.MsgAddingStickerPack(cx))
				svc := a.matrix
				go func() {
					err := svc.SubscribeToRoomPack(context.Background(), ref)
					cx.Post(func() {
						if err != nil {
							a.showErrorToast(err, locales.ReactionAddPackFailed(cx, formatMatrixError(locales.For(cx), err)))
							return
						}
						a.showToast(locales.MsgAddedStickerPack(cx))
					})
				}()
			},
		},
		messageMenuAction{
			ID: "open-pack-room", Icon: lucide.ArrowUpRight, Label: locales.ReactionOpenPackRoom, When: hasPack,
			OnSelect: func(cx *core.Scope) {
				d := details()
				if d.SourcePack == nil || d.SourcePack.RoomID == "" {
					return
				}
				rid := d.SourcePack.RoomID
				var joined bool
				if a.store != nil {
					a.store.WithRLock(func(st *state.Store) {
						_, joined = st.Rooms[rid]
					})
				}
				if joined {
					a.openRoom(rid)
				} else {
					a.openUnjoinedTarget(cx, string(rid), d.SourcePack.Via)
				}
			},
		})
}
