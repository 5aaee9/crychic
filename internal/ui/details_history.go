// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// historyPreviewPhase is where reading an unjoined room's history stands.
type historyPreviewPhase uint8

const (
	// historyPreviewNone shows nothing: a space, a joined room, or a room
	// whose ID is not known yet.
	historyPreviewNone historyPreviewPhase = iota
	historyPreviewLoading
	historyPreviewReady
	// historyPreviewDenied means only members may read the history.
	historyPreviewDenied
	historyPreviewFailed
)

// historyPreview is the history of an unjoined room read for its details.
type historyPreview struct {
	Room  id.RoomID
	Phase historyPreviewPhase
	// Messages are newest first, so earlier pages add to the end of the
	// list without moving what the user is reading.
	Messages []*state.Message
	// Older continues to earlier messages; empty at the start of the room.
	Older        string
	LoadingOlder bool
	OlderFailed  bool
	// serverDenied is set when the server refused, as opposed to the room's
	// summary saying its history is not world readable.
	serverDenied bool
	gen          uint64
}

const historyPreviewTimeout = 15 * time.Second

// historyPreviewStart decides what to show for d's history, given what is
// shown now. It returns the new state and whether to load the newest page.
func historyPreviewStart(cur *historyPreview, d *matrix.RoomDetails) (*historyPreview, bool) {
	if d == nil || !d.Unjoined || d.IsSpace {
		return nil, false
	}
	if !matrix.HistoryPreviewAllowed(d.WorldReadable, d.WorldReadableKnown) {
		return &historyPreview{Room: d.ID, Phase: historyPreviewDenied}, false
	}
	if d.ID == "" {
		return nil, false
	}
	if cur != nil && cur.Room == d.ID && cur.Phase != historyPreviewNone &&
		!(cur.Phase == historyPreviewDenied && !cur.serverDenied) {
		// A refreshed summary of the same room keeps what was read.
		return cur, false
	}
	var gen uint64
	if cur != nil {
		gen = cur.gen + 1
	}
	return &historyPreview{Room: d.ID, Phase: historyPreviewLoading, gen: gen}, true
}

// historyPreviewLoaded applies the newest page, or the error reading it.
func historyPreviewLoaded(cur *historyPreview, page *matrix.HistoryPreview, err error) *historyPreview {
	next := *cur
	switch {
	case errors.Is(err, matrix.ErrHistoryPreviewDenied):
		next.Phase = historyPreviewDenied
		next.serverDenied = true
	case err != nil:
		next.Phase = historyPreviewFailed
	default:
		next.Phase = historyPreviewReady
		next.Messages = nil
		next.Older = ""
		if page != nil {
			next.Messages = appendHistoryNewestFirst(nil, page.Messages)
			next.Older = page.Older
		}
	}
	return &next
}

// historyPreviewOlderLoaded adds an earlier page, or notes the error.
func historyPreviewOlderLoaded(cur *historyPreview, page *matrix.HistoryPreview, err error) *historyPreview {
	next := *cur
	next.LoadingOlder = false
	if err != nil {
		next.OlderFailed = true
		return &next
	}
	next.OlderFailed = false
	next.Older = ""
	if page != nil {
		next.Messages = appendHistoryNewestFirst(cur.Messages, page.Messages)
		next.Older = page.Older
	}
	return &next
}

// appendHistoryNewestFirst appends page, which is oldest first, to msgs in
// newest-first order, skipping messages already listed.
func appendHistoryNewestFirst(msgs, page []*state.Message) []*state.Message {
	seen := make(map[id.EventID]struct{}, len(msgs))
	out := make([]*state.Message, 0, len(msgs)+len(page))
	for _, m := range msgs {
		seen[m.EventID] = struct{}{}
		out = append(out, m)
	}
	for i := len(page) - 1; i >= 0; i-- {
		m := page[i]
		if m == nil {
			continue
		}
		if _, dup := seen[m.EventID]; dup {
			continue
		}
		seen[m.EventID] = struct{}{}
		out = append(out, m)
	}
	return out
}

func (a *App) historyPreviewFunc() func(context.Context, id.RoomID, string) (*matrix.HistoryPreview, error) {
	if a.historyPreviewFn != nil {
		return a.historyPreviewFn
	}
	if a.matrix != nil {
		return a.matrix.PreviewRoomHistory
	}
	return nil
}

// historyPreviewController follows the shown details and reads the history
// of an unjoined room that lets anyone read it.
type historyPreviewController struct {
	a     *App
	cx    *core.Scope
	state *core.Signal[*historyPreview]
}

func (a *App) newHistoryPreviewController(cx *core.Scope) *historyPreviewController {
	c := &historyPreviewController{a: a, cx: cx, state: core.NewSignal[*historyPreview](cx, nil)}
	cx.Effect(func() {
		d := a.detailsData.Get()
		next, load := historyPreviewStart(c.state.GetUntracked(), d)
		c.state.Set(next)
		if load {
			c.load(next.Room, next.gen, "")
		}
	})
	return c
}

func (c *historyPreviewController) load(room id.RoomID, gen uint64, from string) {
	fetch := c.a.historyPreviewFunc()
	if fetch == nil {
		cur := c.state.GetUntracked()
		if cur != nil && cur.Room == room && cur.gen == gen {
			if from == "" {
				c.state.Set(historyPreviewLoaded(cur, nil, errors.New("not signed in")))
			} else {
				c.state.Set(historyPreviewOlderLoaded(cur, nil, errors.New("not signed in")))
			}
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), historyPreviewTimeout)
		defer cancel()
		page, err := fetch(ctx, room, from)
		c.cx.Post(func() {
			cur := c.state.GetUntracked()
			if cur == nil || cur.Room != room || cur.gen != gen {
				return
			}
			if from == "" {
				c.state.Set(historyPreviewLoaded(cur, page, err))
			} else if cur.LoadingOlder && cur.Older == from {
				c.state.Set(historyPreviewOlderLoaded(cur, page, err))
			}
		})
	}()
}

// retry reads the newest page again after it failed.
func (c *historyPreviewController) retry() {
	cur := c.state.GetUntracked()
	if cur == nil || cur.Phase != historyPreviewFailed {
		return
	}
	next := *cur
	next.Phase = historyPreviewLoading
	next.gen++
	c.state.Set(&next)
	c.load(next.Room, next.gen, "")
}

// loadOlder reads the page before the earliest message shown.
func (c *historyPreviewController) loadOlder() {
	cur := c.state.GetUntracked()
	if cur == nil || cur.Phase != historyPreviewReady || cur.Older == "" || cur.LoadingOlder {
		return
	}
	next := *cur
	next.LoadingOlder = true
	next.OlderFailed = false
	c.state.Set(&next)
	c.load(next.Room, next.gen, next.Older)
}

func (c *historyPreviewController) phase() historyPreviewPhase {
	if h := c.state.Get(); h != nil {
		return h.Phase
	}
	return historyPreviewNone
}

func (a *App) historySpinner() core.Node {
	return adwRowTrailingIcon(nsui.Spinner{
		Size:      15,
		LineWidth: 2,
		Tint:      func() core.Color { return a.roles().Accent },
	})
}

// historyPreviewRow is the main page row for an unjoined room's messages.
// It opens the messages page once they are read, and says so plainly when
// only members may read them.
func (a *App) historyPreviewRow(cx *core.Scope, c *historyPreviewController) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		title := func() string { return locales.DetailsHistory(cx) }
		var row core.Node
		switch c.phase() {
		case historyPreviewNone:
			return nil
		case historyPreviewLoading:
			row = a.adwActionRowFunc(cx, title, func() string { return locales.DetailsHistoryLoading(cx) }, a.historySpinner(), nil)
		case historyPreviewDenied:
			row = a.adwActionRowFunc(cx, title, func() string { return locales.DetailsHistoryMembersOnly(cx) }, nil, nil)
		case historyPreviewFailed:
			row = a.adwActionRowFunc(cx, title, func() string { return locales.DetailsHistoryLoadFailed(cx) },
				a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, c.retry), nil)
		case historyPreviewReady:
			subtitle := func() string {
				h := c.state.Get()
				if h == nil || len(h.Messages) == 0 {
					return locales.DetailsHistoryEmpty(cx)
				}
				return a.historyPreviewLine(cx, h.Messages[0])
			}
			if h := c.state.Get(); h == nil || len(h.Messages) == 0 {
				row = a.adwActionRowFunc(cx, title, subtitle, nil, nil)
			} else {
				row = a.adwActionRowFunc(cx, title, subtitle, a.adwChevronIcon(), func() {
					a.detailsPage.Set(detailsPageHistory)
				})
			}
		}
		return core.View{
			TestID:   "details-history-row",
			Children: []core.Node{a.adwPreferencesGroupFunc(cx, nil, nil, row)},
		}
	})
}

// historyPreviewLine is one message as a single line: its sender and what
// it says.
func (a *App) historyPreviewLine(cx *core.Scope, m *state.Message) string {
	msgs := locales.For(cx)
	sender, text := formatMessagePreview(msgs, matrix.BuildMessagePreview(m, a.selfUserID(), false))
	if sender == "" {
		return text
	}
	return msgs.PreviewSenderColon(sender) + text
}

// historyPreviewPage lists the messages read from an unjoined room, newest
// first, with a button for earlier ones at the end.
func (a *App) historyPreviewPage(cx *core.Scope, c *historyPreviewController) []core.Node {
	return []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
		h := c.state.Get()
		if h == nil {
			return nil
		}
		rows := make([]core.Node, 0, len(h.Messages)+1)
		for _, m := range h.Messages {
			rows = append(rows, a.historyMessageRow(cx, m))
		}
		switch {
		case h.OlderFailed:
			rows = append(rows, core.View{
				TestID: "details-history-older",
				Children: []core.Node{a.adwActionRowFunc(cx, func() string { return locales.DetailsHistoryEarlierFailed(cx) }, nil,
					a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, c.loadOlder), nil)},
			})
		case h.LoadingOlder:
			rows = append(rows, core.View{
				TestID:   "details-history-older",
				Children: []core.Node{a.adwActionRowFunc(cx, func() string { return locales.ChatLoadingEarlier(cx) }, nil, a.historySpinner(), nil)},
			})
		case h.Older != "":
			rows = append(rows, core.View{
				TestID: "details-history-older",
				Children: []core.Node{a.adwActionRowFunc(cx, func() string { return locales.DetailsHistoryEarlier(cx) }, nil,
					a.adwChevronIcon(), c.loadOlder)},
			})
		}
		if len(rows) == 0 {
			rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.DetailsHistoryEmpty(cx) }, nil, nil, nil))
		}
		return a.adwPreferencesGroupFunc(cx, nil, nil, rows...)
	})}
}

// historyMessageRow shows one message of a previewed room: who sent it,
// when, and what it says. Room changes show as a muted line.
func (a *App) historyMessageRow(cx *core.Scope, m *state.Message) core.Node {
	msgs := locales.For(cx)
	if m.IsStatus {
		return core.View{
			TestID: "details-history-message-" + string(m.EventID),
			Style:  core.Style{Padding: edgesXY(14, 8)},
			Children: []core.Node{core.Text{
				Content:    formatStatusPlainText(msgs, m),
				Selectable: core.SelectableOn,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12.5, Color: a.roles().TextMuted}
				},
			}},
		}
	}
	preview := matrix.BuildMessagePreview(m, "", false)
	sender, text := formatMessagePreview(msgs, preview)
	if preview.Kind == state.PreviewText {
		// Keep the message's own line breaks.
		text = m.Body
	}
	if sender == "" {
		sender = m.SenderName
	}
	when := formatSidebarTimestamp(msgs, m.Timestamp)
	return core.View{
		TestID: "details-history-message-" + string(m.EventID),
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignStart,
			Padding:    edgesXY(14, 10),
			Gap:        10,
		},
		Children: []core.Node{
			a.adwAvatar(cx,
				func() id.ContentURIString { return m.SenderAvatarMXC },
				func() string { return m.SenderAbbr },
				func() int { return m.SenderColorIdx },
				28, 14, 11),
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								Content:  sender,
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   13,
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Text{
								Content: when,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, FontSize: 12, Color: a.roles().TextMuted}
								},
							},
						},
					},
					core.Text{
						Content:    text,
						Selectable: core.SelectableOn,
						MaxLines:   12,
						StyleFunc: func() core.Style {
							c := a.roles().Text
							if preview.Kind != state.PreviewText {
								c = a.roles().TextSecondary
							}
							return core.Style{FontSize: 13.5, Color: c}
						},
					},
				},
			},
		},
	}
}

// historyPreviewFooter keeps the way to join below the messages, so the
// user can join without going back.
func (a *App) historyPreviewFooter(joinAction core.Node) core.Node {
	return core.View{
		TestID: "details-history-footer",
		StyleFunc: func() core.Style {
			return core.Style{
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				JustifyContent: core.JustifyEnd,
				AlignItems:     core.AlignCenter,
				Borders:        core.Edges{Top: 1},
				BorderColor:    a.roles().Hairline,
				Padding:        core.Edges{Left: 16, Right: 16, Top: 10, Bottom: 12},
			}
		},
		Children: []core.Node{joinAction},
	}
}
