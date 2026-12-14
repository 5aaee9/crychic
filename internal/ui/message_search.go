// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

const (
	localSearchDebounce  = 150 * time.Millisecond
	serverSearchDebounce = 400 * time.Millisecond
)

// messageSearch searches messages within the rooms returned by scope (or every
// joined room when scope is unfiltered) as its query changes: stored messages
// after a short pause in typing, server messages after a longer one. Hits from
// the last query stay until those of the next arrive, so the list does not
// empty and refill on every key. An empty query lists recent mentions while
// mentions reports true, and nothing otherwise.
type messageSearch struct {
	hits    *core.Signal[[]state.SearchHit]
	loading *core.Signal[bool]
	errText *core.Signal[string]
	// next continues the server's results, "" when there are no more.
	next *core.Signal[string]

	run     func(from string)
	pending func()
	stop    func() bool
}

func (a *App) newMessageSearch(cx *core.Scope, scope func() messageScope, query func() string, server func() bool, mentions func() bool) *messageSearch {
	m := &messageSearch{
		hits:    core.NewSignalFunc[[]state.SearchHit](cx, nil, nil),
		loading: core.NewSignal(cx, false),
		errText: core.NewSignal(cx, ""),
		next:    core.NewSignal(cx, ""),
	}
	var gen uint64
	var cancel context.CancelFunc
	cx.Cleanup(func() {
		if m.stop != nil {
			m.stop()
		}
		if cancel != nil {
			cancel()
		}
	})
	fetch := func(q string, roomIDs []id.RoomID, onServer bool, from string, myGen uint64) {
		if a.matrix == nil {
			m.loading.Set(false)
			return
		}
		if cancel != nil {
			cancel()
		}
		ctx, c := context.WithCancel(context.Background())
		cancel = c
		m.loading.Set(true)
		go func() {
			var hits []state.SearchHit
			var next string
			var err error
			switch {
			case q == "":
				hits, err = a.matrix.GetRecentMentions(ctx, roomIDs)
			case onServer:
				page, e := a.matrix.SearchServer(ctx, q, roomIDs, from)
				if err = e; page != nil {
					hits, next = page.Hits, page.NextBatch
				}
			default:
				hits, err = a.matrix.SearchLocal(ctx, q, roomIDs)
			}
			cx.Post(func() {
				if gen != myGen {
					return
				}
				m.loading.Set(false)
				if err != nil {
					m.errText.Set(locales.ModalSearchFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				m.errText.Set("")
				if from != "" {
					hits = append(append([]state.SearchHit(nil), m.hits.GetUntracked()...), hits...)
				}
				m.hits.Set(hits)
				m.next.Set(next)
			})
		}()
	}
	cx.Effect(func() {
		q := strings.TrimSpace(query())
		sc := scope()
		onServer := server()
		showMentions := q == "" && mentions != nil && mentions()
		cx.Untrack(func() {
			if m.stop != nil {
				m.stop()
				m.stop, m.pending = nil, nil
			}
			gen++
			myGen := gen
			m.next.Set("")
			if (q == "" && !showMentions) || (sc.filtered && len(sc.rooms) == 0) {
				if cancel != nil {
					cancel()
					cancel = nil
				}
				m.run = nil
				m.hits.Set(nil)
				m.errText.Set("")
				m.loading.Set(false)
				return
			}
			rooms := sc.rooms
			m.run = func(from string) { fetch(q, rooms, onServer, from, myGen) }
			if q == "" {
				m.run("")
				return
			}
			m.loading.Set(true)
			delay := localSearchDebounce
			if onServer {
				delay = serverSearchDebounce
			}
			m.pending = func() { m.run("") }
			m.stop = cx.AfterFunc(delay, func() {
				m.stop, m.pending = nil, nil
				m.run("")
			})
		})
	})
	return m
}

// now starts the search the pause in typing holds back, as Enter does.
func (m *messageSearch) now() {
	if f := m.pending; f != nil && m.stop != nil && m.stop() {
		m.stop, m.pending = nil, nil
		f()
	}
}

// more loads the server's next page of hits.
func (m *messageSearch) more() {
	if from := m.next.GetUntracked(); from != "" && !m.loading.GetUntracked() && m.run != nil {
		m.run(from)
	}
}

// openSearchHit shows the message h found in its room.
func (a *App) openSearchHit(h state.SearchHit) {
	a.navigateRoom(h.RoomID)
	if h.EventID != "" {
		a.jumpToMessage(h.RoomID, h.EventID)
	}
}

// searchHitRow shows a message found by a search: its sender and time over
// its text, and its room when withRoom is set.
func (a *App) searchHitRow(cx *core.Scope, item func() state.SearchHit, withRoom bool) core.Node {
	header := []core.Node{
		core.Text{
			ContentFunc: func() string { return item().SenderName },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 13, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
			},
		},
	}
	if withRoom {
		header = append(header, core.Text{
			ContentFunc: func() string { return item().RoomName },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 12, Color: a.palette().Subtext0}
			},
		})
	}
	header = append(header,
		core.View{Style: core.Style{FlexGrow: 1}},
		core.Text{
			ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().Timestamp) },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.NoShrink, FontSize: 11.5, Color: a.palette().Subtext0}
			},
		},
	)
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 10, FlexGrow: 1, MinWidth: core.Pt(0)},
		Children: []core.Node{
			a.adwAvatar(cx,
				func() id.ContentURIString { return item().SenderAvatarMXC },
				func() string { return item().SenderAbbr },
				func() int { return item().SenderColorIdx },
				32, 999, 13),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: header,
					},
					core.Text{
						ContentFunc: func() string { return item().Body },
						MaxLines:    2,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext1}
						},
					},
				},
			},
		},
	}
}
