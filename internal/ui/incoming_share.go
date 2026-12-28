// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// incomingShareRequest holds normalized content shared into Crychic from
// another app via the system share sheet (Android ACTION_SEND / iOS Share Extension).
type incomingShareRequest struct {
	Text  string
	Files []core.File
}

// newIncomingShareRequest normalizes platform SharedItems into composer text
// and temporary files. Returns nil when items contain no usable text or files.
func newIncomingShareRequest(items []mobile.SharedItem) *incomingShareRequest {
	if len(items) == 0 {
		return nil
	}
	var texts []string
	var files []core.File
	for _, it := range items {
		if path := strings.TrimSpace(it.Path); path != "" {
			name := strings.TrimSpace(it.Name)
			if name == "" {
				name = filepath.Base(path)
			}
			mimeType := inferFileMIME(name, path, it.MIME, nil)
			var size int64
			if st, err := os.Stat(path); err == nil {
				size = st.Size()
			}
			files = append(files, core.File{
				Path:      path,
				Name:      name,
				MIME:      mimeType,
				Size:      size,
				Temporary: true,
			})
		}
		subj := strings.TrimSpace(it.Subject)
		txt := strings.TrimSpace(it.Text)
		switch {
		case subj != "" && txt != "":
			if txt == subj || strings.HasPrefix(txt, subj+"\n") {
				texts = append(texts, txt)
			} else {
				texts = append(texts, subj+"\n"+txt)
			}
		case txt != "":
			texts = append(texts, txt)
		case subj != "":
			texts = append(texts, subj)
		}
	}
	joined := strings.Join(texts, "\n")
	if joined == "" && len(files) == 0 {
		return nil
	}
	return &incomingShareRequest{
		Text:  joined,
		Files: files,
	}
}

// cleanupIncomingShare deletes cache-backed temporary files from an unconsumed
// or cancelled incoming share.
func cleanupIncomingShare(req *incomingShareRequest) {
	if req == nil {
		return
	}
	for _, f := range req.Files {
		if f.Temporary && f.Path != "" {
			_ = os.Remove(f.Path)
		}
	}
}

func (req *incomingShareRequest) allImages() bool {
	if req == nil || len(req.Files) == 0 {
		return false
	}
	for _, f := range req.Files {
		if !strings.HasPrefix(strings.ToLower(f.MIME), "image/") {
			return false
		}
	}
	return true
}

func (a *App) initIncomingShare(cx *core.Scope) {
	a.pendingIncomingShare = core.NewSignal[*incomingShareRequest](cx, nil)
	mobile.OnShared(cx, func(items []mobile.SharedItem) {
		req := newIncomingShareRequest(items)
		if req == nil {
			return
		}
		if prev := a.pendingIncomingShare.GetUntracked(); prev != nil {
			cleanupIncomingShare(prev)
		}
		a.pendingIncomingShare.Set(req)
	})
	cx.Effect(func() {
		pending := a.pendingIncomingShare.Get()
		mode := a.startupState.Get()
		_ = a.rev.Get()
		if pending == nil || mode == startupPending || mode == "loading" {
			return
		}
		cx.Untrack(func() {
			a.pendingIncomingShare.Set(nil)
			if mode == startupDowngrade || mode == "error" {
				cleanupIncomingShare(pending)
				return
			}
			var ready bool
			a.store.WithRLock(func(st *state.Store) {
				ready = st.Account.LoggedIn && st.Account.Verified
			})
			if !ready {
				cleanupIncomingShare(pending)
				a.showToast(locales.ModalShareSignInRequired(cx))
				return
			}
			if a.incomingShareTarget == nil {
				cleanupIncomingShare(pending)
				return
			}
			if prev := a.incomingShareTarget.GetUntracked(); prev != nil {
				cleanupIncomingShare(prev)
			}
			a.incomingShareTarget.Set(pending)
		})
	})
}

// applyIncomingShare opens room to and stages req's text and files into its
// composer without sending. Ownership of req.Files transfers to enqueueUploads.
func (a *App) applyIncomingShare(cx *core.Scope, to id.RoomID, req *incomingShareRequest) {
	if to == "" || req == nil {
		cleanupIncomingShare(req)
		return
	}
	a.selectRoom(to)
	if req.Text != "" && a.composer != nil {
		cur := a.composer.text.GetUntracked()
		next := req.Text
		if strings.TrimSpace(cur) != "" {
			next = strings.TrimRight(cur, "\n") + "\n" + req.Text
		}
		a.composer.clearDraftTranslation()
		a.composer.text.Set(next)
		a.saveComposerDraft(composerTarget{Room: to}, next)
	}
	if len(req.Files) > 0 {
		a.enqueueUploads(composerTarget{Room: to}, req.Files)
	}
	if !isMobilePlatform(cx) && a.composerFocus != nil {
		a.composerFocus.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (req *incomingShareRequest) localImageThumbs() []state.PreviewThumb {
	if req == nil || len(req.Files) == 0 {
		return nil
	}
	var out []state.PreviewThumb
	for _, f := range req.Files {
		if len(out) >= state.MaxPreviewThumbs {
			break
		}
		if f.Path != "" && strings.HasPrefix(strings.ToLower(f.MIME), "image/") {
			out = append(out, state.PreviewThumb{LocalPath: f.Path, MIME: f.MIME, Size: f.Size})
		}
	}
	return out
}

func (a *App) incomingShareDialog(cx *core.Scope) core.Node {
	inc := func() *incomingShareRequest { return a.incomingShareTarget.Get() }
	fileLabel := func(r *incomingShareRequest) string {
		if r == nil || len(r.Files) == 0 {
			return ""
		}
		if len(r.Files) == 1 {
			return r.Files[0].Name
		}
		return locales.ModalShareFileCount(cx, len(r.Files))
	}

	preview := core.Show{
		When: func() bool { return a.incomingShareTarget.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    "share-incoming-preview",
				StyleFunc: a.roomPickerPreviewCardStyle,
				Children: []core.Node{
					core.Show{
						When: func() bool {
							r := inc()
							return r != nil && len(r.Files) > 0 && len(r.localImageThumbs()) == 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.FileText(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
								},
							}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							a.richPreviewTextView(
								func() (textview.Document, []state.PreviewThumb) {
									r := inc()
									if r == nil {
										return textview.Document{}, nil
									}
									p := a.roles()
									thumbs := r.localImageThumbs()
									if len(thumbs) > 0 {
										var doc textview.Document
										if strings.TrimSpace(r.Text) != "" {
											doc = markdownPreviewDocument(r.Text, p.Fill, p.Text)
										} else {
											doc = richPreviewDocument("", fileLabel(r), p.Fill, p.Text)
										}
										return prependPreviewThumbs(doc, thumbs), thumbs
									}
									if len(r.Files) > 0 {
										return richPreviewDocument("", fileLabel(r), p.Fill, p.Text), nil
									}
									return markdownPreviewDocument(r.Text, p.Fill, p.Text), nil
								},
								1,
								func() core.Style {
									return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
								},
								uiPt(16),
							),
							core.Show{
								When: func() bool {
									r := inc()
									return r != nil && len(r.Files) > 0 && len(r.localImageThumbs()) == 0 && strings.TrimSpace(r.Text) != ""
								},
								Then: func(cx *core.Scope) core.Node {
									return a.previewTextView(
										func() textview.Document {
											r := inc()
											if r == nil {
												return textview.Document{}
											}
											p := a.roles()
											return markdownPreviewDocument(r.Text, p.Fill, p.TextMuted)
										},
										1,
										func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
										},
										uiPt(16),
									)
								},
							},
						},
					},
				},
			}
		},
	}

	return a.roomPickerDialog(cx, roomPickerSpec{
		Open:          func() bool { return a.incomingShareTarget.Get() != nil },
		ResetKey:      func() any { return a.incomingShareTarget.Get() },
		EvtTypes:      func() []string { return []string{event.EventMessage.Type} },
		TitleFunc:     func() string { return locales.ModalShareToTitle(cx) },
		ButtonFunc:    func() string { return locales.ModalShareToButton(cx) },
		EmptyTextFunc: func() string { return locales.ModalShareNoRooms(cx) },
		Preview:       preview,
		OnClose: func() {
			if req := a.incomingShareTarget.GetUntracked(); req != nil {
				cleanupIncomingShare(req)
			}
			a.incomingShareTarget.Set(nil)
		},
		OnConfirm: func(room state.Room) func(context.Context) error {
			req := a.incomingShareTarget.GetUntracked()
			a.incomingShareTarget.Set(nil)
			a.applyIncomingShare(cx, room.ID, req)
			return nil
		},
		SearchTestID: "share-search",
		ListTestID:   "share-room-list",
		ErrorTestID:  "share-error",
	})
}
