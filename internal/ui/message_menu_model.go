// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type messageMenuAction struct {
	ID          string
	Icon        func() *core.SVG
	Label       func(*core.Scope) string
	When        func() bool
	OnSelect    func(*core.Scope)
	Destructive bool
}

type messageMenuEntryKind uint8

const (
	messageMenuItem messageMenuEntryKind = iota
	messageMenuSplit
	messageMenuSubmenu
)

type messageMenuEntry struct {
	Kind               messageMenuEntryKind
	Action             messageMenuAction
	Primary, Secondary messageMenuAction
	Key                string
	Icon               func() *core.SVG
	Label              func(*core.Scope) string
	Items              []messageMenuAction
}

type messageMenuSection struct {
	ID      string
	Entries []messageMenuEntry
}

func menuItemEntry(action messageMenuAction) messageMenuEntry {
	return messageMenuEntry{Kind: messageMenuItem, Action: action}
}

func menuSplitEntry(primary, secondary messageMenuAction) messageMenuEntry {
	return messageMenuEntry{Kind: messageMenuSplit, Primary: primary, Secondary: secondary}
}

func menuSubmenuEntry(key string, icon func() *core.SVG, label func(*core.Scope) string, items ...messageMenuAction) messageMenuEntry {
	return messageMenuEntry{Kind: messageMenuSubmenu, Key: key, Icon: icon, Label: label, Items: items}
}

func actionVisible(action messageMenuAction) bool {
	return action.When == nil || action.When()
}

func resolveSplitEntry(entry messageMenuEntry) (messageMenuEntry, bool) {
	primary, secondary := actionVisible(entry.Primary), actionVisible(entry.Secondary)
	switch {
	case primary && secondary:
		return entry, true
	case primary:
		return menuItemEntry(entry.Primary), true
	case secondary:
		return menuItemEntry(entry.Secondary), true
	default:
		return messageMenuEntry{}, false
	}
}

func resolveSubmenuEntry(entry messageMenuEntry) (messageMenuEntry, bool) {
	visible := make([]messageMenuAction, 0, len(entry.Items))
	for _, action := range entry.Items {
		if actionVisible(action) {
			visible = append(visible, action)
		}
	}
	switch len(visible) {
	case 0:
		return messageMenuEntry{}, false
	case 1:
		return menuItemEntry(visible[0]), true
	default:
		entry.Items = visible
		return entry, true
	}
}

func resolveMessageMenuEntry(entry messageMenuEntry) (messageMenuEntry, bool) {
	switch entry.Kind {
	case messageMenuSplit:
		return resolveSplitEntry(entry)
	case messageMenuSubmenu:
		return resolveSubmenuEntry(entry)
	default:
		return entry, actionVisible(entry.Action)
	}
}

func sectionVisible(section messageMenuSection) bool {
	for _, entry := range section.Entries {
		if _, ok := resolveMessageMenuEntry(entry); ok {
			return true
		}
	}
	return false
}

// Resolve inside a tracked computation; only the gaps between returned sections need separators.
func resolveMessageMenuSections(sections []messageMenuSection) []messageMenuSection {
	visible := make([]messageMenuSection, 0, len(sections))
	for _, section := range sections {
		var entries []messageMenuEntry
		for _, entry := range section.Entries {
			if resolved, ok := resolveMessageMenuEntry(entry); ok {
				entries = append(entries, resolved)
			}
		}
		if len(entries) > 0 {
			visible = append(visible, messageMenuSection{ID: section.ID, Entries: entries})
		}
	}
	return visible
}

type messageMenuTargetKind uint8

const (
	messageMenuText messageMenuTargetKind = iota
	messageMenuAuto
	messageMenuMedia
	messageMenuSticker
	messageMenuFile
	messageMenuLocation
	messageMenuReplySnippet
	messageMenuAttachmentPane
)

func resolveMessageMenuKind(kind messageMenuTargetKind, m *state.Message) messageMenuTargetKind {
	if kind != messageMenuAuto || m == nil || len(m.Gallery) > 0 {
		if kind == messageMenuAuto {
			return messageMenuText
		}
		return kind
	}
	switch {
	case m.IsSticker && isImageMessage(m):
		return messageMenuSticker
	case isImageMessage(m) || isVideoMessage(m):
		return messageMenuMedia
	case isAttachmentMessage(m):
		return messageMenuFile
	case isLocationMessage(m):
		return messageMenuLocation
	default:
		return messageMenuText
	}
}

type messageMenuTarget struct {
	Kind    messageMenuTargetKind
	Message func() *state.Message
	// Only media actions use this projection. Event actions always address Message.
	Media             func() *state.Message
	InThread          bool
	SelectedText      func() string
	HoveredLink       func() string
	ActiveReplacement func() (messageTranslation, bool)
	OpenLightbox      func()
	StickerDetails    func() matrix.ReactionDetails
	ReplyTargetFull   func() bool
	ReplyFromEventID  func() id.EventID
	OnJumpToMessage   func(*core.Scope)
	NoLongPress       bool
	OpenAt            *func(core.Point)
}

// Build on popup mount, tracking changes to the target and its send state.
func (a *App) buildMessageMenuSections(target messageMenuTarget) []messageMenuSection {
	msg := target.Message()
	if msg == nil || msg.IsIgnored {
		return nil
	}
	target.Kind = resolveMessageMenuKind(target.Kind, msg)
	if target.Kind == messageMenuAttachmentPane {
		var entries []messageMenuEntry
		if target.HoveredLink != nil {
			entries = []messageMenuEntry{a.linkMenuEntry(target.HoveredLink)}
		} else {
			entries = a.mediaMenuEntries(target)
		}
		if target.OnJumpToMessage != nil {
			entries = append(entries, menuItemEntry(a.jumpMenuAction(target)))
		}
		return []messageMenuSection{{ID: "content", Entries: entries}}
	}
	snippet := target.Kind == messageMenuReplySnippet
	if !snippet && (msg.SendError != "" || canCancelSending(msg)) {
		return []messageMenuSection{
			{ID: "unsent", Entries: a.unsentMenuEntries(target.Message)},
			{ID: "content", Entries: []messageMenuEntry{menuItemEntry(a.copyTextMenuAction(target))}},
		}
	}
	var sections []messageMenuSection
	if target.HoveredLink != nil {
		sections = append(sections, messageMenuSection{ID: "link", Entries: []messageMenuEntry{a.linkMenuEntry(target.HoveredLink)}})
	}
	if !snippet && canRerequestKey(msg) {
		sections = append(sections, messageMenuSection{ID: "decrypt", Entries: []messageMenuEntry{a.rerequestKeyMenuEntry(target.Message)}})
	}
	sections = append(sections, messageMenuSection{ID: "interact", Entries: a.interactionMenuEntries(target)})
	var content []messageMenuEntry
	switch target.Kind {
	case messageMenuMedia, messageMenuSticker, messageMenuFile:
		content = a.mediaMenuEntries(target)
	case messageMenuLocation:
		content = []messageMenuEntry{a.locationMenuEntry(target.Message)}
	default:
		content = []messageMenuEntry{menuItemEntry(a.copyTextMenuAction(target))}
	}
	if !snippet {
		content = append(content, menuItemEntry(a.messageTranscriptionAction(target.Message)))
		content = append(content, menuItemEntry(a.messageTranslationAction(target.Message)))
	}
	content = append(content, a.moreMenuEntry(target))
	return append(sections,
		messageMenuSection{ID: "content", Entries: content},
		messageMenuSection{ID: "danger", Entries: []messageMenuEntry{menuItemEntry(messageMenuAction{
			ID: "delete", Icon: lucide.Trash, Label: locales.MsgDelete, Destructive: true,
			When:     func() bool { return a.canDeleteMessage(target.Message()) },
			OnSelect: func(*core.Scope) { a.startDeleteMessage(target.Message()) },
		})}},
	)
}
