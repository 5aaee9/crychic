// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// richEditorHandle exposes imperative controls over a mounted Crychic rich
// editor without leaking ProseMirror transaction plumbing to callers.
type richEditorHandle struct {
	session   *richeditor.Session
	profile   mxrich.Profile
	editorRef *richeditor.Ref
	boxRef    *core.Ref
	docRev    *core.Signal[int]
	openLink  func()
	openMath  func(pos int, display bool, initial string)
	syncGuard func(md string)
}

func newRichEditorHandle() *richEditorHandle {
	return &richEditorHandle{
		editorRef: new(richeditor.Ref),
		boxRef:    new(core.Ref),
	}
}

func (h *richEditorHandle) Focus() {
	if h != nil && h.editorRef != nil {
		h.editorRef.Focus()
	}
}

func (h *richEditorHandle) Blur() {
	if h != nil && h.editorRef != nil {
		h.editorRef.Blur()
	}
}

func (h *richEditorHandle) Session() *richeditor.Session {
	if h == nil {
		return nil
	}
	return h.session
}

func (h *richEditorHandle) PageBounds(pos int) core.Bounds {
	if h == nil || h.editorRef == nil {
		return core.Bounds{}
	}
	return h.editorRef.PageBounds(pos)
}

func (h *richEditorHandle) Markdown() string {
	if h == nil || h.session == nil {
		return ""
	}
	if h.profile == mxrich.ProfilePlain {
		return mxrich.EncodePlainText(h.session.State().Doc)
	}
	return mxrich.EncodeMarkdown(h.session.State().Doc)
}

func (h *richEditorHandle) RunCommand(name string, args richeditor.Attrs) bool {
	if h == nil || h.session == nil {
		return false
	}
	return h.session.RunNamed(name, args)
}

func (h *richEditorHandle) InsertText(s string) {
	if h == nil || h.session == nil || s == "" {
		return
	}
	h.session.TypeText(s, nil)
}

func (h *richEditorHandle) InsertMention(uid, label string) bool {
	if h == nil || h.session == nil {
		return false
	}
	if h.profile == mxrich.ProfilePlain {
		h.session.TypeText(uid+" ", nil)
		return true
	}
	ok := h.session.RunNamed(mxrich.CmdInsertMention, richeditor.Attrs{"id": uid, "label": label})
	if ok {
		h.session.TypeText(" ", nil)
	}
	return ok
}

func (h *richEditorHandle) InsertRoomMention(target, label string) bool {
	if h == nil || h.session == nil {
		return false
	}
	if h.profile == mxrich.ProfilePlain {
		h.session.TypeText(target+" ", nil)
		return true
	}
	ok := h.session.RunNamed(mxrich.CmdInsertRoomMention, richeditor.Attrs{"target": target, "label": label})
	if ok {
		h.session.TypeText(" ", nil)
	}
	return ok
}

func (h *richEditorHandle) InsertCustomEmote(src id.ContentURIString, shortcode, alt string) bool {
	if h == nil || h.session == nil {
		return false
	}
	st := h.session.State()
	from := st.Selection.From()
	needLead := true
	if from > 0 {
		prev := st.Doc.TextBetween(max(from-1, 0), from, "\n", "")
		if prev == " " || prev == "\n" || prev == "\t" {
			needLead = false
		}
	}
	if needLead {
		h.session.TypeText(" ", nil)
	}
	if h.profile == mxrich.ProfilePlain {
		h.session.TypeText(":"+shortcode+": ", nil)
		return true
	}
	ok := h.session.RunNamed(mxrich.CmdInsertCustomEmote, richeditor.Attrs{
		"src":       string(src),
		"shortcode": shortcode,
		"alt":       alt,
	})
	if ok {
		h.session.TypeText(" ", nil)
	}
	return ok
}

func (h *richEditorHandle) DeleteBackward() {
	if h == nil || h.session == nil || !h.session.Editable() {
		return
	}
	if h.session.HandleKey("Backspace") {
		return
	}
	if h.session.State().Selection.Empty() {
		h.session.MoveChar(-1, true)
	}
	h.session.Run(richeditor.DeleteSelection)
}

// SetMatrixHTML loads a Matrix HTML body (or plain fallback) directly into the
// session and returns its Markdown representation so callers can sync drafts.
func (h *richEditorHandle) SetMatrixHTML(body, formattedBody string) string {
	if h == nil || h.session == nil {
		return body
	}
	if h.profile == mxrich.ProfilePlain {
		md := body
		if richSchema, err := mxrich.NewSchema(mxrich.ProfileMessage); err == nil {
			if richDoc, err := mxrich.DecodeMatrix(richSchema, body, formattedBody); err == nil && richDoc != nil {
				md = mxrich.EncodeMarkdown(richDoc)
			}
		}
		if plainDoc := mxrich.DecodePlainText(h.session.State().Schema, md); plainDoc != nil {
			h.session.SetContent(plainDoc)
			moveSelectionToEnd(h.session)
		}
		if h.syncGuard != nil {
			h.syncGuard(md)
		}
		return md
	}
	doc, err := mxrich.DecodeMatrix(h.session.State().Schema, body, formattedBody)
	if err != nil || doc == nil {
		return body
	}
	h.session.SetContent(doc)
	moveSelectionToEnd(h.session)
	md := mxrich.EncodeMarkdown(h.session.State().Doc)
	if h.syncGuard != nil {
		h.syncGuard(md)
	}
	return md
}

func moveSelectionToEnd(s *richeditor.Session) {
	if s == nil {
		return
	}
	st := s.State()
	sel := richeditor.SelectionAtEnd(st.Doc)
	tr := st.Tr().SetSelection(sel).ScrollIntoView()
	tr.Origin = richeditor.OriginAPI
	s.Dispatch(tr)
}

// richEditorOptions configures Crychic's unified Libadwaita rich-text editor.
type richEditorOptions struct {
	Profile              mxrich.Profile
	TestID               string
	Handle               *richEditorHandle
	Value                func() string
	OnChange             func(string)
	RoomID               func() id.RoomID
	PlaceholderFunc      func() string
	ReturnKeyTypeFunc    func() core.ReturnKeyType
	EnterSends           func() bool
	ShiftEnterSends      func() bool
	OnSubmit             func()
	OnModEnter           func()
	OnEmptyUp            func() bool
	OnPageScroll         func(dir int) bool
	OnPaste              func(core.PasteEvent) bool
	OnContentSizeChange  func(core.Size)
	OnFocus              func()
	OnBlur               func()
	OnCompositionChange  func(core.Composition)
	ExtraPlugins         []*richeditor.Plugin
	StyleFunc            func() core.Style
	ContentPadding       func() core.Edges
	ContentGap           func() core.Points
	FontFamily           func() string
	FontSize             func() core.Points
	LineHeight           func() core.Points
	TextScale            func() float32
	DisableBubbleMenu    bool
	BubbleMenuEmoji      bool
	BubbleMenuSuppressed func() bool
	BubbleMenuClampRef   *core.Ref
	DisableContextMenu   bool
	ContextMenuStyle     core.Style
}

// richEditorDecodeOptions resolves Matrix mentions and custom emotes for roomID.
func (a *App) richEditorDecodeOptions(roomIDFn func() id.RoomID) mxrich.DecodeOptions {
	return mxrich.DecodeOptions{
		ResolveUserDisplayName: func(uid id.UserID) string {
			var rid id.RoomID
			if roomIDFn != nil {
				rid = roomIDFn()
			}
			return a.resolveRichUserName(uid, rid)
		},
		ResolveEmote: func(shortcode string) (mxrich.EmoteInfo, bool) {
			var rid id.RoomID
			if roomIDFn != nil {
				rid = roomIDFn()
			}
			packs := a.customEmojiPacks(rid)
			if len(packs) == 0 {
				return mxrich.EmoteInfo{}, false
			}
			idx := matrix.NewEmoteIndex(packs)
			cands := idx.Candidates(shortcode)
			if len(cands) != 1 {
				return mxrich.EmoteInfo{}, false
			}
			em := cands[0].Emoji
			if !mxrich.IsValidMXC(string(em.URL)) {
				return mxrich.EmoteInfo{}, false
			}
			return mxrich.EmoteInfo{
				Src:       em.URL,
				Shortcode: shortcode,
				Alt:       em.Body,
			}, true
		},
	}
}

func (a *App) resolveRichUserName(uid id.UserID, rid id.RoomID) string {
	if a.store == nil || uid == "" {
		return ""
	}
	var name string
	a.store.WithRLock(func(st *state.Store) {
		if rid != "" {
			for _, m := range st.Members[rid] {
				if m.UserID == uid && m.DisplayName != "" {
					name = m.DisplayName
					return
				}
			}
		}
		if st.Account.UserID == uid && st.Account.DisplayName != "" {
			name = st.Account.DisplayName
			return
		}
	})
	return name
}

// richEditor renders Crychic's unified Matrix rich-text editor over
// nsgo/base/richeditor with Libadwaita styling, live nsgo-rich formula and
// Mermaid diagram NodeViews, Matrix pills, floating caret/selection BubbleMenu
// with [Rich text | Markdown] mode toggle, link/formula popovers, and desktop
// right-click edit menu.
func (a *App) richEditor(cx *core.Scope, opts richEditorOptions) core.Node {
	handle := opts.Handle
	if handle == nil {
		handle = newRichEditorHandle()
	}
	if handle.editorRef == nil {
		handle.editorRef = new(richeditor.Ref)
	}
	if handle.boxRef == nil {
		handle.boxRef = new(core.Ref)
	}

	bubbleOpen := core.NewSignal(cx, false)
	localMarkdown := core.NewSignal(cx, opts.Profile == mxrich.ProfilePlain)
	isMarkdown := func() bool {
		if opts.Profile == mxrich.ProfilePlain {
			return true
		}
		if a.composerMarkdownMode != nil {
			return a.composerMarkdownMode.Get()
		}
		return localMarkdown.Get()
	}
	setMarkdownMode := func(markdown bool) {
		if opts.Profile == mxrich.ProfilePlain || isMarkdown() == markdown {
			return
		}
		if a.composerMarkdownMode != nil {
			a.setComposerMarkdownMode(markdown)
		} else {
			localMarkdown.Set(markdown)
		}
	}

	docRev := core.NewSignal(cx, 0)
	handle.docRev = docRev
	composing := core.NewSignal(cx, false)
	focused := core.NewSignal(cx, false)
	contextMenuOpen := core.NewSignal(cx, false)

	linkPopoverOpen := core.NewSignal(cx, false)
	linkPopoverAnchor := core.NewSignal(cx, core.Bounds{})
	linkPopoverHref := core.NewSignal(cx, "")
	linkPopoverErr := core.NewSignal(cx, false)

	mathPopover := core.NewSignal[*mathPopoverState](cx, nil)

	emojiPopoverOpen := core.NewSignal(cx, false)
	emojiPopoverAnchor := core.NewSignal(cx, core.Bounds{})

	var openEmojiPicker func()
	if opts.BubbleMenuEmoji {
		openEmojiPicker = func() {
			sess := handle.session
			if sess == nil || !sess.Editable() {
				return
			}
			pos := sess.State().Selection.From()
			bounds := handle.PageBounds(pos)
			if bounds.Size.Height == 0 {
				if b, ok := handle.boxRef.Bounds(); ok {
					bounds = b
				}
			}
			emojiPopoverAnchor.Set(bounds)
			bubbleOpen.Set(false)
			emojiPopoverOpen.Set(true)
		}
	}

	openLinkEditor := func() {
		sess := handle.session
		if sess == nil || !sess.Editable() {
			return
		}
		st := sess.State()
		href := activeLinkHref(st)
		pos := st.Selection.From()
		bounds := handle.PageBounds(pos)
		if bounds.Size.Height == 0 {
			if b, ok := handle.boxRef.Bounds(); ok {
				bounds = b
			}
		}
		linkPopoverHref.Set(href)
		linkPopoverErr.Set(false)
		linkPopoverAnchor.Set(bounds)
		linkPopoverOpen.Set(true)
	}
	handle.openLink = openLinkEditor

	openMathEditor := func(pos int, display bool, initial string) {
		sess := handle.session
		if sess == nil || !sess.Editable() {
			return
		}
		anchorPos := pos
		if anchorPos < 0 {
			anchorPos = sess.State().Selection.From()
		}
		bounds := handle.PageBounds(anchorPos)
		if bounds.Size.Height == 0 {
			if b, ok := handle.boxRef.Bounds(); ok {
				bounds = b
			}
		}
		mathPopover.Set(&mathPopoverState{
			Pos:     pos,
			Display: display,
			Source:  initial,
			Anchor:  bounds,
		})
	}
	handle.openMath = openMathEditor

	decodeOpts := a.richEditorDecodeOptions(opts.RoomID)
	buildSession := func(profile mxrich.Profile) *richeditor.Session {
		profOpts := opts
		profOpts.Profile = profile
		extraExts := []richeditor.Extension{
			crychicRichKeyExtension(profOpts, composing, openLinkEditor),
		}
		if len(opts.ExtraPlugins) > 0 {
			extraPlugins := opts.ExtraPlugins
			extraExts = append(extraExts, richeditor.Extension{
				Name:     "crychicExtraPlugins",
				Priority: 2000,
				Plugins:  func(*richeditor.Schema) []*richeditor.Plugin { return extraPlugins },
			})
		}
		s, err := mxrich.NewSession(mxrich.Options{
			Profile: profile,
			OpenLink: func(href string) {
				if isSafeExternalURL(href) && core.CheckLinkURL(href) == nil {
					cx.OpenURL(href, nil)
				}
			},
			ExtraExtensions: extraExts,
		})
		if err != nil {
			s, _ = mxrich.NewSession(mxrich.Options{Profile: profile})
		}
		return s
	}
	decodeInto := func(s *richeditor.Session, profile mxrich.Profile, md string) {
		if s == nil {
			return
		}
		var doc *richeditor.Node
		if profile == mxrich.ProfilePlain {
			doc = mxrich.DecodePlainText(s.State().Schema, md)
		} else {
			var decErr error
			doc, decErr = mxrich.DecodeMarkdownWithOptions(s.State().Schema, md, decodeOpts)
			if decErr != nil {
				return
			}
		}
		if doc != nil {
			s.SetContent(doc)
			moveSelectionToEnd(s)
		}
	}

	activeProfile := opts.Profile
	if core.Untracked(cx, isMarkdown) {
		activeProfile = mxrich.ProfilePlain
	}
	initialSess := buildSession(activeProfile)
	activeSess := core.NewSignal(cx, initialSess)
	handle.session = initialSess
	handle.profile = activeProfile
	var unsub func()
	bindSub := func(s *richeditor.Session) {
		if unsub != nil {
			unsub()
			unsub = nil
		}
		if s != nil {
			unsub = s.Subscribe(func(*richeditor.State, []*richeditor.Transaction) {
				docRev.Update(func(n int) int { return n + 1 })
			})
		}
	}
	bindSub(initialSess)
	cx.Cleanup(func() {
		if unsub != nil {
			unsub()
			unsub = nil
		}
		handle.session = nil
	})

	lastSynced := ""
	syncing := false
	handle.syncGuard = func(md string) {
		lastSynced = md
	}

	// Swap between Rich Text and Markdown sessions in place via EditorFunc so
	// richeditor.View (and its native Android EditText sink) never unmounts or
	// bounces the software keyboard.
	cx.Effect(func() {
		wantProfile := opts.Profile
		if isMarkdown() {
			wantProfile = mxrich.ProfilePlain
		}
		if wantProfile == activeProfile {
			return
		}
		cx.Untrack(func() {
			curMD := lastSynced
			if handle.session != nil {
				curMD = handle.Markdown()
			}
			nextSess := buildSession(wantProfile)
			syncing = true
			decodeInto(nextSess, wantProfile, curMD)
			syncing = false
			lastSynced = curMD
			activeProfile = wantProfile
			handle.profile = wantProfile
			handle.session = nextSess
			bindSub(nextSess)
			activeSess.Set(nextSess)
			docRev.Update(func(n int) int { return n + 1 })
		})
	})

	if opts.Value != nil {
		cx.Effect(func() {
			next := opts.Value()
			sess := handle.session
			if next == lastSynced || sess == nil {
				return
			}
			lastSynced = next
			syncing = true
			decodeInto(sess, activeProfile, next)
			syncing = false
			docRev.Update(func(n int) int { return n + 1 })
		})
	}

	textScale := opts.TextScale
	if textScale == nil {
		textScale = func() float32 { return 1 }
	}
	fontSizeFn := opts.FontSize
	if fontSizeFn == nil {
		fontSizeFn = func() core.Points { return scalePt(uiPt(13.5), textScale()) }
	}
	lineHeightFn := opts.LineHeight
	if lineHeightFn == nil {
		lineHeightFn = func() core.Points { return scalePt(uiPt(19), textScale()) }
	}

	view := richeditor.View{
		EditorFunc:        activeSess.Get,
		Ref:               handle.editorRef,
		TestID:            opts.TestID,
		PlaceholderFunc:   opts.PlaceholderFunc,
		ReturnKeyTypeFunc: opts.ReturnKeyTypeFunc,
		NodeViews:         a.richEditorNodeViews(cx, opts, textScale, fontSizeFn, lineHeightFn, openMathEditor),
		DetailsMarker:     a.richEditorDetailsMarker,
		TaskCheckbox:      a.richEditorTaskCheckbox,
		LinkHint:          a.richEditorLinkHint,
		StylesFunc: func() richeditor.Styles {
			return a.richEditorStyles(opts, textScale(), fontSizeFn(), lineHeightFn())
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				MinWidth:   core.Pt(0),
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
			}
			if opts.StyleFunc != nil {
				st = st.Merge(opts.StyleFunc())
			}
			return st
		},
		OnChange: func(int) {
			if syncing || handle.session == nil {
				return
			}
			md := handle.Markdown()
			if md == lastSynced {
				return
			}
			lastSynced = md
			if opts.OnChange != nil {
				opts.OnChange(md)
			}
		},
		OnPaste:             opts.OnPaste,
		OnContentSizeChange: opts.OnContentSizeChange,
		OnFocus: func() {
			focused.Set(true)
			if opts.OnFocus != nil {
				opts.OnFocus()
			}
		},
		OnBlur: func() {
			focused.Set(false)
			if !linkPopoverOpen.GetUntracked() && mathPopover.GetUntracked() == nil && !emojiPopoverOpen.GetUntracked() {
				bubbleOpen.Set(false)
			}
			if opts.OnBlur != nil {
				opts.OnBlur()
			}
		},
		OnCompositionChange: func(c core.Composition) {
			composing.Set(c.Composing)
			if opts.OnCompositionChange != nil {
				opts.OnCompositionChange(c)
			}
		},
		EditMenuActionsFunc: func() []core.SelectionAction {
			if !isMobilePlatform(cx) || opts.DisableBubbleMenu {
				return nil
			}
			if opts.BubbleMenuSuppressed != nil && opts.BubbleMenuSuppressed() {
				return nil
			}
			sess := handle.Session()
			if sess == nil || !sess.Editable() || inCodeBlock(sess.State()) {
				return nil
			}
			return []core.SelectionAction{{Name: "format", Label: locales.InputMenuFormat(cx)}}
		},
		OnEditMenuAction: func(name string) {
			if name == "format" && !opts.DisableBubbleMenu {
				bubbleOpen.Set(true)
			}
		},
	}

	clampRef := opts.BubbleMenuClampRef
	if clampRef == nil {
		clampRef = handle.boxRef
	}
	bubbleTwoRows := func() bool {
		minWidth := uiPt(376)
		if opts.BubbleMenuEmoji {
			minWidth = uiPt(406)
		}
		if b, ok := clampRef.Bounds(); ok && b.Size.Width > 0 {
			return b.Size.Width < minWidth
		}
		if w := core.Points(a.logicalWidth()); w > 0 {
			return w < minWidth+uiPt(24)
		}
		return false
	}
	bubbleContent := func() core.Node {
		if composing.Get() || linkPopoverOpen.Get() || mathPopover.Get() != nil || emojiPopoverOpen.Get() || contextMenuOpen.Get() {
			return nil
		}
		if opts.BubbleMenuSuppressed != nil && opts.BubbleMenuSuppressed() {
			return nil
		}
		_ = docRev.Get()
		sess := activeSess.Get()
		if sess == nil || !sess.Editable() {
			return nil
		}
		st := sess.State()
		sel, ok := st.Selection.(*richeditor.TextSelection)
		if !ok {
			return nil
		}
		if isMobilePlatform(cx) {
			if !focused.Get() || !bubbleOpen.Get() {
				return nil
			}
		} else if sel.Empty() && (!focused.Get() || !bubbleOpen.Get()) {
			return nil
		}
		if inCodeBlock(st) {
			return nil
		}
		leading := a.composerModeToggle(cx, isMarkdown, setMarkdownMode)
		return a.richEditorBubbleMenu(cx, handle.Session, docRev, leading, bubbleTwoRows(), openLinkEditor, func() {
			openMathFromSelection(handle.Session(), openMathEditor)
		}, openEmojiPicker)
	}

	var clampedBubble core.Node = core.Group{}
	if !opts.DisableBubbleMenu {
		menuWidth := core.NewSignal[core.Points](cx, 0)
		bubbleShown := core.NewMemo(cx, func() bool { return bubbleContent() != nil })
		clampedBubble = core.Presence{
			When: bubbleShown.Get,
			Then: func(popCx *core.Scope) core.Node {
				stays := func() bool { return popCx.Present() && bubbleShown.Get() }
				var content core.Node
				var lastAnchor core.Bounds
				return core.Overlay{
					Placement: core.PlaceTop,
					Align:     core.AlignStart,
					Offset:    uiPt(6),
					Margin:    uiPt(4),
					TestID:    "rich-editor-bubble-menu",
					Closing:   func() bool { return !popCx.Present() },
					AnchorBounds: func() core.Bounds {
						if !stays() {
							return lastAnchor
						}
						sess := handle.editorRef.Session()
						if sess == nil {
							return lastAnchor
						}
						_ = docRev.Get()
						st := sess.State()
						fromB := handle.PageBounds(st.Selection.From())
						toB := handle.PageBounds(st.Selection.To())
						if fromB.Size.Height == 0 && toB.Size.Height == 0 {
							if b, ok := handle.boxRef.Bounds(); ok {
								fromB = b
								toB = b
							}
						}
						topY := fromB.Origin.Y
						botY := fromB.Origin.Y + fromB.Size.Height
						if toB.Size.Height > 0 {
							if toB.Origin.Y < topY || fromB.Size.Height == 0 {
								topY = toB.Origin.Y
							}
							if b := toB.Origin.Y + toB.Size.Height; b > botY {
								botY = b
							}
						}
						centerX := (fromB.Origin.X + toB.Origin.X + toB.Size.Width) / 2
						mw := menuWidth.Get()
						x := centerX - mw/2
						if clampB, ok := clampRef.Bounds(); ok && clampB.Size.Width > 0 {
							left := clampB.Origin.X
							right := clampB.Origin.X + clampB.Size.Width
							if mw > 0 && clampB.Size.Width > mw {
								if x < left {
									x = left
								}
								if x+mw > right {
									x = right - mw
								}
							} else {
								x = left
							}
						}
						lastAnchor = core.Bounds{
							Origin: core.Point{X: x, Y: topY},
							Size:   core.Size{Width: mw, Height: max(botY-topY, 0)},
						}
						return lastAnchor
					},
					StyleFunc: func() core.Style {
						p := a.roles()
						st := core.Style{
							Padding:      core.All(uiPt(4)),
							CornerRadius: uiPt(10),
							Background:   p.Popover,
							BorderWidth:  1,
							BorderColor:  p.Border,
							Color:        p.Text,
							Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
						}
						if !popCx.Present() {
							st.Opacity = core.Alpha(0)
						}
						return st
					},
					Children: []core.Node{
						core.View{
							OnLayout: func(b core.Bounds) {
								// Account for Overlay's Padding(4) + BorderWidth(1) on both sides.
								total := b.Size.Width + uiPt(8) + 2
								if b.Size.Width > 0 && total != menuWidth.GetUntracked() {
									menuWidth.Set(total)
								}
							},
							Children: []core.Node{
								core.Dynamic(func(*core.Scope) core.Node {
									if stays() {
										content = bubbleContent()
									}
									return content
								}),
							},
						},
					},
				}
			},
		}
	}

	var editorNode core.Node = view
	if !opts.DisableContextMenu {
		editorNode = a.adwRichEditorContextMenu(cx, opts.ContextMenuStyle, contextMenuOpen, handle.Session, docRev, view)
	}

	var (
		tapDownFocused bool
		tapMoved       bool
		tapDownPos     core.Point
	)
	return core.View{
		Ref:          handle.boxRef,
		TouchPassive: true,
		OnTouchCapture: func(e core.TouchEvent) {
			if opts.DisableBubbleMenu {
				return
			}
			switch e.Phase {
			case core.TouchStart:
				tapDownFocused = focused.GetUntracked()
				tapMoved = false
				if len(e.Touches) > 0 {
					tapDownPos = e.Touches[0].PagePosition
				}
				if isMobilePlatform(cx) && bubbleOpen.GetUntracked() {
					bubbleOpen.Set(false)
				}
			case core.TouchMove:
				if !tapMoved && len(e.Touches) > 0 {
					dx := e.Touches[0].PagePosition.X - tapDownPos.X
					dy := e.Touches[0].PagePosition.Y - tapDownPos.Y
					if dx*dx+dy*dy > 36 {
						tapMoved = true
					}
				}
			case core.TouchEnd:
				if !isMobilePlatform(cx) && tapDownFocused && !tapMoved {
					bubbleOpen.Set(!bubbleOpen.GetUntracked())
				}
				tapDownFocused = false
				tapMoved = false
			case core.TouchCancel:
				tapDownFocused = false
				tapMoved = false
			}
		},
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinWidth:   core.Pt(0),
			MinHeight:  core.Pt(0),
		},
		Children: []core.Node{
			editorNode,
			clampedBubble,
			a.richEditorLinkPopover(cx, handle, linkPopoverOpen, linkPopoverAnchor, linkPopoverHref, linkPopoverErr),
			a.richEditorMathPopover(cx, handle, mathPopover),
			a.richEditorEmojiPopover(cx, handle, opts.RoomID, emojiPopoverOpen, emojiPopoverAnchor),
		},
	}
}

func crychicRichKeyExtension(opts richEditorOptions, composing *core.Signal[bool], openLink func()) richeditor.Extension {
	return richeditor.Extension{
		Name:     "crychicRichKeys",
		Priority: 1000,
		Keys: func(s *richeditor.Schema) map[string]richeditor.Command {
			bindings := map[string]richeditor.Command{
				"Mod-k": func(_ *richeditor.State, d func(*richeditor.Transaction)) bool {
					if d != nil && openLink != nil {
						openLink()
					}
					return true
				},
				"Enter": func(st *richeditor.State, d func(*richeditor.Transaction)) bool {
					if composing != nil && composing.GetUntracked() {
						return true
					}
					return handleRichEnter(st, d, opts)
				},
				"Shift-Enter": func(st *richeditor.State, d func(*richeditor.Transaction)) bool {
					if composing != nil && composing.GetUntracked() {
						return true
					}
					return handleRichShiftEnter(st, d, opts)
				},
			}
			if opts.Profile != mxrich.ProfilePlain {
				bindings["Mod-Shift-m"] = func(st *richeditor.State, d func(*richeditor.Transaction)) bool {
					if code := st.Schema.Marks["code"]; code != nil {
						return richeditor.ToggleMark(code, nil)(st, d)
					}
					return false
				}
				bindings["Mod-Shift-."] = func(st *richeditor.State, d func(*richeditor.Transaction)) bool {
					if bq := st.Schema.Nodes["blockquote"]; bq != nil {
						return richeditor.WrapIn(bq, nil)(st, d) || richeditor.Lift(st, d)
					}
					return false
				}
			}
			if opts.OnModEnter != nil {
				modified := func(_ *richeditor.State, d func(*richeditor.Transaction)) bool {
					if d != nil {
						opts.OnModEnter()
					}
					return true
				}
				bindings["Ctrl-Enter"] = modified
				bindings["Mod-Enter"] = modified
			}
			if opts.OnEmptyUp != nil {
				bindings["ArrowUp"] = func(st *richeditor.State, d func(*richeditor.Transaction)) bool {
					if !mxrich.IsBlankDoc(st.Doc) {
						return false
					}
					if d == nil {
						return true
					}
					return opts.OnEmptyUp()
				}
			}
			if opts.OnPageScroll != nil {
				bindings["PageUp"] = func(_ *richeditor.State, d func(*richeditor.Transaction)) bool {
					if d == nil {
						return true
					}
					return opts.OnPageScroll(-1)
				}
				bindings["PageDown"] = func(_ *richeditor.State, d func(*richeditor.Transaction)) bool {
					if d == nil {
						return true
					}
					return opts.OnPageScroll(1)
				}
			}
			return bindings
		},
	}
}

func handleRichEnter(st *richeditor.State, d func(*richeditor.Transaction), opts richEditorOptions) bool {
	if inStructuredEnterContext(st) {
		return false
	}
	if opts.EnterSends != nil && opts.EnterSends() {
		if opts.OnSubmit != nil {
			if d != nil {
				opts.OnSubmit()
			}
			return true
		}
		return false
	}
	if opts.Profile == mxrich.ProfilePlain {
		return richeditor.SplitBlock(st, d)
	}
	return insertChatNewline(st, d)
}

func handleRichShiftEnter(st *richeditor.State, d func(*richeditor.Transaction), opts richEditorOptions) bool {
	if opts.ShiftEnterSends != nil && opts.ShiftEnterSends() {
		if opts.OnSubmit != nil {
			if d != nil {
				opts.OnSubmit()
			}
			return true
		}
		return false
	}
	if inCodeBlock(st) {
		return false
	}
	if opts.Profile == mxrich.ProfilePlain {
		return richeditor.SplitBlock(st, d)
	}
	return insertChatNewline(st, d)
}

// inStructuredEnterContext reports whether Enter should use ProseMirror's
// native block behavior (code blocks, lists, headings, details summaries,
// blockquotes, tables) rather than sending or inserting a chat line break.
func inStructuredEnterContext(st *richeditor.State) bool {
	if st == nil {
		return false
	}
	r := st.Selection.FromPos()
	for d := r.Depth; d >= 1; d-- {
		switch r.Node(d).Type.Name {
		case "codeBlock", "bulletList", "orderedList", "taskList", "listItem", "taskItem", "heading", "detailsSummary", "blockquote", "tableCell", "tableHeader":
			return true
		}
	}
	return false
}

func inCodeBlock(st *richeditor.State) bool {
	if st == nil {
		return false
	}
	r := st.Selection.FromPos()
	return r.Depth >= 1 && r.Parent().Type.Name == "codeBlock"
}

// insertChatNewline inserts a hardBreak for a single Enter in a paragraph, and
// promotes a second consecutive Enter directly after a hardBreak into a new
// paragraph split so both compact line breaks and multi-paragraph drafts feel
// natural.
func insertChatNewline(st *richeditor.State, d func(*richeditor.Transaction)) bool {
	hb := st.Schema.Nodes["hardBreak"]
	if hb == nil {
		return false
	}
	sel, ok := st.Selection.(*richeditor.TextSelection)
	if ok && sel.Empty() {
		r := st.Doc.Resolve(sel.From())
		if r.Depth == 1 && r.Parent().Type.Name == "paragraph" && r.ParentOffset > 0 {
			if before := r.NodeBefore(); before != nil && before.Type.Name == "hardBreak" {
				tr := st.Tr().Delete(sel.From()-before.NodeSize(), sel.From())
				if tr.Err == nil {
					// Split the paragraph right where the trailing hardBreak stood.
					tr.Split(tr.Selection().From(), 1, nil)
					if tr.Err == nil {
						if d != nil {
							d(tr.ScrollIntoView())
						}
						return true
					}
				}
			}
		}
	}
	tr := st.Tr().ReplaceSelectionWith(hb.Create(nil, nil, nil), false).ScrollIntoView()
	if d != nil {
		d(tr)
	}
	return true
}

func activeLinkHref(st *richeditor.State) string {
	if st == nil {
		return ""
	}
	linkType := st.Schema.Marks["link"]
	if linkType == nil {
		return mxrich.PlainActiveLinkHref(st)
	}
	marks := st.StoredMarks
	if marks == nil {
		marks = st.Selection.FromPos().MarksHere()
	}
	for _, m := range marks {
		if m.Type == linkType {
			if href, ok := m.Attrs["href"].(string); ok {
				return href
			}
		}
	}
	from, to := st.Selection.From(), st.Selection.To()
	if from < to {
		var found string
		st.Doc.NodesBetween(from, to, func(n *richeditor.Node, _ int, _ *richeditor.Node, _ int) bool {
			if found != "" {
				return false
			}
			for _, m := range n.Marks {
				if m.Type == linkType {
					if href, ok := m.Attrs["href"].(string); ok && href != "" {
						found = href
						return false
					}
				}
			}
			return true
		}, 0)
		return found
	}
	return ""
}

func openMathFromSelection(sess *richeditor.Session, open func(pos int, display bool, initial string)) {
	if sess == nil || open == nil {
		return
	}
	st := sess.State()
	if ns, ok := st.Selection.(*richeditor.NodeSelection); ok && ns.Node != nil {
		switch ns.Node.Type.Name {
		case mxrich.NodeMathInline:
			open(ns.From(), false, ns.Node.AttrStr("tex"))
			return
		case mxrich.NodeMathBlock:
			open(ns.From(), true, ns.Node.AttrStr("tex"))
			return
		}
	}
	from, to := st.Selection.From(), st.Selection.To()
	selected := ""
	if from < to {
		selected = strings.TrimSpace(st.Doc.TextBetween(from, to, " ", ""))
	}
	open(-1, false, selected)
}

func (a *App) richEditorStyles(opts richEditorOptions, scale float32, fontSize, lineHeight core.Points) richeditor.Styles {
	p := a.roles()
	pt := func(base core.Points) core.Points { return scalePt(base, scale) }
	mono := a.effectiveMonoFontFamily()
	fontFamily := ""
	if opts.FontFamily != nil {
		fontFamily = opts.FontFamily()
	}
	pad := core.Edges{Left: uiPt(4), Top: uiPt(4), Right: uiPt(4), Bottom: uiPt(4)}
	if opts.ContentPadding != nil {
		pad = opts.ContentPadding()
	}
	gap := uiPt(4)
	if opts.ContentGap != nil {
		gap = opts.ContentGap()
	}
	codeStyle := core.Style{
		FontFamily:   mono,
		FontSize:     pt(uiPt(13)),
		LineHeight:   pt(uiPt(19)),
		Background:   p.FillStrong,
		CornerRadius: uiPt(4),
		Color:        p.Text,
	}
	cellBorders := core.Style{
		Borders:     core.Edges{Right: 1, Bottom: 1},
		BorderColor: p.Border,
		Padding:     core.Symmetric(uiPt(4), uiPt(8)),
		Gap:         uiPt(4),
		MinWidth:    core.Pt(0),
	}
	listStyle := core.Style{Padding: core.Edges{Left: uiPt(20)}, Gap: uiPt(2)}
	return richeditor.Styles{
		Content: core.Style{
			FontFamily: fontFamily,
			FontSize:   fontSize,
			LineHeight: lineHeight,
			Color:      p.Text,
			Padding:    pad,
			Gap:        gap,
		},
		Nodes: map[string]core.Style{
			"heading[level=1]": {FontSize: pt(uiPt(19)), LineHeight: pt(uiPt(25)), FontWeight: core.FontWeightBold, Margin: core.Edges{Top: uiPt(4)}},
			"heading[level=2]": {FontSize: pt(uiPt(17)), LineHeight: pt(uiPt(23)), FontWeight: core.FontWeightBold, Margin: core.Edges{Top: uiPt(4)}},
			"heading[level=3]": {FontSize: pt(uiPt(15.5)), LineHeight: pt(uiPt(22)), FontWeight: core.FontWeightSemibold, Margin: core.Edges{Top: uiPt(2)}},
			"heading[level=4]": {FontSize: pt(uiPt(14.5)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold},
			"heading[level=5]": {FontSize: pt(uiPt(14)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold},
			"heading[level=6]": {FontSize: pt(uiPt(14)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold, Color: p.TextMuted},
			"blockquote": {
				Borders:      core.Edges{Left: uiPt(3)},
				BorderColors: core.EdgeColors{Left: p.FillStrong},
				Padding:      core.Edges{Left: uiPt(10)},
				Gap:          uiPt(4),
				Color:        p.TextSecondary,
			},
			"codeBlock": {
				FontFamily: mono,
				FontSize:   pt(uiPt(13)),
				LineHeight: pt(uiPt(19)),
				Color:      p.Text,
			},
			"bulletList":     listStyle,
			"orderedList":    listStyle,
			"taskList":       listStyle,
			"listItem":       {Gap: uiPt(2)},
			"taskItem":       {Gap: uiPt(2)},
			"details":        {Gap: uiPt(4)},
			"detailsSummary": {FontWeight: core.FontWeightMedium},
			"detailsContent": {Padding: core.Edges{Left: uiPt(20)}, Gap: uiPt(4)},
			"horizontalRule": {Height: core.Pt(1), Background: p.Hairline, Margin: core.Symmetric(uiPt(4), 0)},
			"table":          {Borders: core.Edges{Top: 1, Left: 1}, BorderColor: p.Border},
			"tableCell":      cellBorders,
			"tableHeader":    cellBorders.Merge(core.Style{Background: p.Fill, FontWeight: core.FontWeightSemibold}),
		},
		Marks: map[string]core.Style{
			"bold":        {FontWeight: core.FontWeightSemibold},
			"italic":      {FontStyle: core.FontStyleItalic},
			"strike":      {TextDecoration: core.TextDecorationLineThrough},
			"underline":   {TextDecoration: core.TextDecorationUnderline},
			"code":        codeStyle,
			"link":        {Color: p.Accent, TextDecoration: core.TextDecorationUnderline},
			"subscript":   {FontSize: pt(uiPt(11))},
			"superscript": {FontSize: pt(uiPt(11))},
			mxrich.MarkSpoiler: {
				Background:          p.FillStrong,
				CornerRadius:        uiPt(4),
				Color:               p.TextSecondary,
				TextDecoration:      core.TextDecorationUnderline,
				TextDecorationStyle: core.DecorationDotted,
				TextDecorationColor: p.TextMuted,
			},
			mxrich.NodeCustomEmote: {VerticalAlign: core.VerticalAlignMiddle},
			mxrich.NodeMathInline:  {VerticalAlign: core.VerticalAlignMiddle},
			mxrich.NodeMention:     {VerticalAlign: core.VerticalAlignMiddle},
			mxrich.NodeRoomMention: {VerticalAlign: core.VerticalAlignMiddle},
		},
		Placeholder:     core.Style{Color: p.TextFaint},
		Caret:           core.Style{Background: p.Accent},
		Selection:       core.Style{Background: p.Selection},
		Composition:     core.Style{TextDecoration: core.TextDecorationUnderline},
		GapCursor:       core.Style{Background: p.Text},
		DropCursor:      core.Style{Background: p.Accent},
		DragSource:      core.Style{Opacity: core.Alpha(0.4)},
		SelectedNode:    core.Style{OutlineWidth: 2, OutlineColor: p.Accent, CornerRadius: uiPt(6)},
		SelectedCell:    core.Style{Background: p.Selection},
		SelectionHandle: core.Style{CornerRadius: uiPt(5), Background: p.Accent},
		ListMarker:      core.Style{Color: p.TextMuted},
		TaskCheckbox: core.Style{
			Left:           core.Pt(-uiPt(20)),
			Width:          core.Pt(uiPt(16)),
			Height:         core.Pt(uiPt(16)),
			CornerRadius:   uiPt(4),
			BorderWidth:    1,
			BorderColor:    p.Border,
			Background:     p.Field,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Selected:       &core.Style{Background: p.Accent, BorderColor: p.Accent},
		},
		DetailsMarker:      core.Style{Width: core.Pt(uiPt(20)), Height: core.Pt(lineHeight), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		TableResizeHandle:  core.Style{Background: p.Accent},
		TableGrip:          core.Style{Background: p.TextMuted, CornerRadius: uiPt(3)},
		TableDropIndicator: core.Style{Background: p.Accent},
	}
}

func (a *App) richEditorDetailsMarker(cx *core.Scope, open func() bool) core.Node {
	env := cx.Env()
	return core.View{
		StyleFunc: func() core.Style {
			var deg float32
			if open() {
				deg = 90
				if env.RTL() {
					deg = -90
				}
			}
			st := core.Style{Transform: core.Transform{Rotate: deg}}
			if !env.ReduceMotion() {
				st.Transition = core.Transition{Duration: 150 * time.Millisecond, Easing: snappyCurve, Properties: core.TransitionTransform}
			}
			return st
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					if env.RTL() {
						return lucide.ChevronLeft()
					}
					return lucide.ChevronRight()
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted}
				},
			},
		},
	}
}

func (a *App) richEditorTaskCheckbox(_ *core.Scope, checked func() bool) core.Node {
	return core.Show{
		When: checked,
		Then: func(*core.Scope) core.Node {
			return core.Icon{
				SVG: lucide.Check(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(11), Color: a.roles().OnAccent}
				},
			}
		},
	}
}

func (a *App) richEditorLinkHint(h base.LinkHint) core.Node {
	label := h.Head + h.Rest
	if label == "" {
		return nil
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Padding:      core.Symmetric(uiPt(4), uiPt(8)),
				CornerRadius: uiPt(6),
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				MaxWidth:     core.Pt(uiPt(320)),
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(12), Color: p.Shadow}},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:  label,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextSecondary}
				},
			},
		},
	}
}

// compactRichEditorOptions configures the lighter ProfileCompact rich editor
// used for room topics and user bios.
type compactRichEditorOptions struct {
	TestID          string
	Handle          *richEditorHandle
	RoomID          func() id.RoomID
	Value           func() string
	OnChange        func(string)
	PlaceholderFunc func() string
	MinHeight       core.Points
	MaxHeight       core.Points
}

func (a *App) compactRichEditor(cx *core.Scope, opts compactRichEditorOptions) core.Node {
	minH := opts.MinHeight
	if minH == 0 {
		minH = uiPt(42)
	}
	maxH := opts.MaxHeight
	if maxH == 0 {
		maxH = uiPt(112)
	}
	return a.richEditor(cx, richEditorOptions{
		Profile:         mxrich.ProfileCompact,
		TestID:          opts.TestID,
		Handle:          opts.Handle,
		RoomID:          opts.RoomID,
		Value:           opts.Value,
		OnChange:        opts.OnChange,
		PlaceholderFunc: opts.PlaceholderFunc,
		BubbleMenuEmoji: true,
		FontSize:        func() core.Points { return uiPt(13.5) },
		LineHeight:      func() core.Points { return uiPt(19) },
		ContentPadding:  func() core.Edges { return core.Edges{Left: uiPt(2), Top: uiPt(2), Right: uiPt(2), Bottom: uiPt(2)} },
		StyleFunc: func() core.Style {
			return core.Style{
				MinWidth:  core.Pt(0),
				MinHeight: core.Pt(minH),
				MaxHeight: core.Pt(maxH),
			}
		},
		ContextMenuStyle: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinWidth:   core.Pt(0),
		},
	})
}
