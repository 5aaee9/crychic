// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const globalSearchDebounce = 300 * time.Millisecond

// localPeopleMatching lists the members of joined rooms other than self whose
// name or user ID contains query, those starting with it first.
func localPeopleMatching(st *state.Store, query string, limit int) []matrix.DirectoryUser {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	seen := make(map[id.UserID]bool)
	var prefix, other []matrix.DirectoryUser
	for _, members := range st.Members {
		for _, m := range members {
			if m.UserID == "" || m.UserID == st.Account.UserID || seen[m.UserID] {
				continue
			}
			name := strings.ToLower(m.DisplayName)
			uid := strings.ToLower(string(m.UserID))
			u := matrix.DirectoryUser{UserID: m.UserID, DisplayName: state.NameBesideUserID(m.DisplayName, m.UserID), AvatarMXC: m.AvatarMXC}
			switch {
			case strings.HasPrefix(name, q), strings.HasPrefix(uid, q), strings.HasPrefix(strings.TrimPrefix(uid, "@"), q):
				prefix = append(prefix, u)
			case strings.Contains(name, q), strings.Contains(uid, q):
				other = append(other, u)
			default:
				continue
			}
			seen[m.UserID] = true
		}
	}
	byName := func(x, y matrix.DirectoryUser) int {
		if c := strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName)); c != 0 {
			return c
		}
		return strings.Compare(string(x.UserID), string(y.UserID))
	}
	slices.SortFunc(prefix, byName)
	slices.SortFunc(other, byName)
	out := append(prefix, other...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func publicRoomName(d matrix.DirectoryRoom) string {
	switch {
	case d.Name != "":
		return d.Name
	case d.Alias != "":
		return string(d.Alias)
	}
	return string(d.RoomID)
}

// globalSearchPage is the public rooms loaded so far for one query.
type globalSearchPage struct {
	rooms []matrix.DirectoryRoom
	next  string
}

// paletteFetch runs one kind of remote search of the palette, which a newer
// one replaces.
type paletteFetch struct {
	cx     *core.Scope
	gen    uint64
	stop   func() bool
	cancel context.CancelFunc
}

// start drops the search under way and runs run after delay, or none when
// run is nil. run gets a context the next start cancels, and post, which
// calls its function on the UI thread unless a newer start came since.
func (f *paletteFetch) start(delay time.Duration, run func(ctx context.Context, post func(func()))) {
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.gen++
	if run == nil {
		return
	}
	mine := f.gen
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	post := func(fn func()) {
		f.cx.Post(func() {
			if f.gen == mine {
				fn()
			}
		})
	}
	f.stop = f.cx.AfterFunc(delay, func() {
		f.stop = nil
		go run(ctx, post)
	})
}

// paletteParsed is a palette query taken apart.
type paletteParsed struct {
	mode      paletteMode
	text      string
	msg       parsedMessageQuery
	target    paletteTarget
	hasTarget bool
}

func (p paletteParsed) searchingMessages() bool {
	return p.mode == paletteMessages || (p.mode == paletteAll && p.msg.hasFilters())
}

func (p paletteParsed) same(q paletteParsed) bool {
	return p.mode == q.mode && p.text == q.text && p.msg.same(q.msg) && p.hasTarget == q.hasTarget && p.target.key() == q.target.key()
}

// palettePreview describes the target of the query keyed key.
type palettePreview struct {
	key  string
	room *state.SpaceChildRoom
	user *matrix.DirectoryUser
}

func (a *App) openGlobalSearch() { a.openGlobalSearchIn(paletteAll) }

// openGlobalSearchIn opens the search palette searching in mode.
func (a *App) openGlobalSearchIn(mode paletteMode) {
	if a.globalSearchOpen == nil {
		return
	}
	a.globalSearchScopes.Set(nil)
	a.globalSearchMode.Set(mode)
	a.globalSearchQuery.Set("")
	a.globalSearchOpen.Set(true)
}

// openRoomMessageSearch opens the search palette in message mode pre-filtered
// to roomID (or unfiltered when roomID is empty or unknown).
func (a *App) openRoomMessageSearch(roomID id.RoomID) {
	if a.globalSearchOpen == nil {
		return
	}
	var refs []searchScopeRef
	if roomID != "" && a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			if r := st.TimelineRoomLocked(roomID); r != nil {
				kind := messageFilterRoom
				if r.IsSpace {
					kind = messageFilterSpace
				}
				refs = []searchScopeRef{{kind: kind, roomID: roomID}}
			}
		})
	}
	a.globalSearchScopes.Set(refs)
	a.globalSearchMode.Set(paletteMessages)
	a.globalSearchQuery.Set("")
	a.globalSearchOpen.Set(true)
}

func (a *App) searchScopePills(scroll *core.Ref, remove func(searchScopeRef), closeDialog func()) core.Node {
	scopes := a.globalSearchScopes
	key := func(ref searchScopeRef) string { return string(ref.roomID) }
	pill := func(cx *core.Scope, item func() searchScopeRef, _ func() int) core.Node {
		ref := item()
		return a.adwRoomPill(cx, adwRoomPillOptions{
			Target: func() string { return string(ref.roomID) },
			LabelFormat: func(name string) string {
				if name != "" && name != string(ref.roomID) {
					return name
				}
				if ref.kind == messageFilterSpace {
					return locales.DetailsKindSpace(cx)
				}
				return locales.DetailsKindRoom(cx)
			},
			TestID:     "global-search-scope-" + string(ref.roomID),
			BeforeOpen: closeDialog,
			OnRemove:   func() { remove(ref) },
		})
	}
	return core.Show{
		When: func() bool { return len(scopes.Get()) > 0 },
		Then: func(*core.Scope) core.Node {
			return core.Scroll{
				Ref:           scroll,
				TestID:        "global-search-scopes",
				Horizontal:    true,
				HideIndicator: true,
				Style:         core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(32)},
				Children: []core.Node{core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Height: core.Pt(32), FlexShrink: core.NoShrink},
					Children: []core.Node{core.Each(scopes.Get, key, pill)},
				}},
			}
		},
	}
}

func (a *App) globalSearchDialog(cx *core.Scope) core.Node {
	open := a.globalSearchOpen
	query := a.globalSearchQuery
	scopes := a.globalSearchScopes
	parsed := core.NewMemoFunc(cx, func() paletteParsed {
		q := query.Get()
		mode := a.globalSearchMode.Get()
		text := strings.TrimSpace(q)
		p := paletteParsed{mode: mode, text: text}
		if mode == paletteMessages || mode == paletteAll {
			p.msg = parseMessageQuery(q)
		}
		p.target, p.hasTarget = mode.target(text)
		return p
	}, paletteParsed.same)
	mode := func() paletteMode { return parsed.Get().mode }

	// server is the other server whose directory is searched, "" for the
	// user's own.
	server := core.NewSignal(cx, a.accountPrefs().Get().LastDirectoryServer)
	serverDraft := core.NewSignal(cx, "")
	addingServer := core.NewSignal(cx, false)
	kind := core.NewSignal(cx, matrix.DirectoryAnyKind)
	network := core.NewSignal(cx, matrix.DirectoryNetworkFilter{})
	// networks are those bridged into the user's homeserver, loaded once
	// per opening.
	networks := core.NewSignalFunc[[]matrix.DirectoryNetwork](cx, nil, nil)
	savedServers := core.NewSignalFunc(cx, a.accountPrefs().Get().DirectoryServers, nil)
	saveServers := func(edit func([]string) []string) {
		p := a.accountPrefs().Save(func(p *config.AccountPreferences) { p.DirectoryServers = edit(p.DirectoryServers) })
		savedServers.Set(p.DirectoryServers)
	}
	onServer := core.NewSignal(cx, false)

	page := core.NewSignal[*globalSearchPage](cx, nil)
	directory := core.NewSignal(cx, paletteStatus{})
	// people is nil until the user directory answers the current query.
	people := core.NewSignal[*[]matrix.DirectoryUser](cx, nil)
	peopleStatus := core.NewSignal(cx, paletteStatus{})
	preview := core.NewSignalFunc(cx, palettePreview{}, nil)
	// joining is the ID of the row being joined.
	joining := core.NewSignal(cx, "")
	dirFetch := &paletteFetch{cx: cx}
	peopleFetch := &paletteFetch{cx: cx}
	targetFetch := &paletteFetch{cx: cx}
	cx.Cleanup(func() {
		dirFetch.start(0, nil)
		peopleFetch.start(0, nil)
		targetFetch.start(0, nil)
	})
	msgScope := core.NewMemoFunc(cx, func() messageScope {
		_ = a.rev.Get()
		if !open.Get() {
			return messageScope{}
		}
		p := parsed.Get()
		if !p.searchingMessages() || p.msg.editing != nil {
			return messageScope{}
		}
		return a.resolveMessageScope(scopes.Get(), p.msg.filters)
	}, messageScope.equal)
	messages := a.newMessageSearch(cx, msgScope.Get, func() string {
		p := parsed.Get()
		if open.Get() && p.searchingMessages() && p.msg.editing == nil {
			return p.msg.text
		}
		return ""
	}, onServer.Get, func() bool {
		p := parsed.Get()
		return open.Get() && p.searchingMessages() && p.msg.editing == nil
	})

	// The server picked last is where the next opening starts.
	cx.Effect(func() {
		srv := server.Get()
		cx.Untrack(func() {
			if a.accountPrefs().Get().LastDirectoryServer != srv {
				a.accountPrefs().Save(func(p *config.AccountPreferences) { p.LastDirectoryServer = srv })
			}
		})
	})
	// A bridged network belongs to the user's own server, so another
	// server starts again from Matrix rooms.
	cx.Effect(func() {
		_ = server.Get()
		cx.Untrack(func() { network.Set(matrix.DirectoryNetworkFilter{}) })
	})
	cx.Effect(func() {
		if !open.Get() || a.matrix == nil {
			return
		}
		cx.Untrack(func() {
			svc := a.matrix
			go func() {
				// The menu shows only Matrix and every network when the
				// list fails, as when none is bridged.
				list, _ := svc.DirectoryNetworks(context.Background())
				cx.Post(func() {
					if open.GetUntracked() {
						networks.Set(list)
					}
				})
			}()
		})
	})

	loadDirectory := func(q, srv string, net matrix.DirectoryNetworkFilter, k matrix.DirectoryKind, since string, delay time.Duration) {

		directory.Set(paletteStatus{loading: true})
		dirFetch.start(delay, func(ctx context.Context, post func(func())) {
			res, err := a.matrix.SearchRoomDirectory(ctx, q, srv, net, k, since)
			if err == nil && since == "" && k == matrix.DirectoryAnyKind {
				// Rooms the network's bridge names lead, since the
				// directory may not list them until they are opened.
				bridged, _ := a.matrix.SearchBridgedRooms(ctx, net, strings.TrimSpace(q))
				res.Rooms = mergeDirectoryRooms(bridged, res.Rooms)
			}
			post(func() {
				if err != nil {
					directory.Set(paletteStatus{err: locales.GlobalSearchPublicFailed(cx, a.inlineMatrixError(locales.For(cx), err))})
					return
				}
				directory.Set(paletteStatus{})
				next := &globalSearchPage{next: res.NextBatch}
				if prev := page.GetUntracked(); since != "" && prev != nil {
					next.rooms = slices.Clone(prev.rooms)
				}
				next.rooms = append(next.rooms, res.Rooms...)
				page.Set(next)
			})
		})
	}
	// Typing keeps the results of the last query until those of the new
	// one arrive, so the list does not empty and refill on every key.
	cx.Effect(func() {
		p := parsed.Get()
		isOpen := open.Get()
		srv, net, k := server.Get(), network.Get(), kind.Get()
		cx.Untrack(func() {
			if !isOpen || p.mode != paletteRooms || a.matrix == nil {
				dirFetch.start(0, nil)
				directory.Set(paletteStatus{})
				if !isOpen {
					page.Set(nil)
				}
				return
			}
			loadDirectory(p.text, srv, net, k, "", globalSearchDebounce)
		})
	})
	cx.Effect(func() {
		p := parsed.Get()
		isOpen := open.Get()
		cx.Untrack(func() {
			if !isOpen || p.mode != palettePeople || p.text == "" || a.matrix == nil {
				peopleFetch.start(0, nil)
				peopleStatus.Set(paletteStatus{})
				people.Set(nil)
				return
			}
			peopleStatus.Set(paletteStatus{loading: true})
			peopleFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				res, err := a.matrix.SearchUserDirectory(ctx, p.text)
				if err == nil {
					// People on bridged networks follow, best effort.
					bridged, _ := a.matrix.SearchBridgedUsers(ctx, strings.TrimSpace(p.text))
					res.Users = mergeDirectoryUsers(res.Users, bridged)
				}
				post(func() {
					if err != nil {
						peopleStatus.Set(paletteStatus{err: locales.GlobalSearchPeopleFailed(cx, a.inlineMatrixError(locales.For(cx), err))})
						return
					}
					peopleStatus.Set(paletteStatus{})
					people.Set(&res.Users)
				})
			})
		})
	})
	// A room or user named in full is described before it is opened, so a
	// mistyped address shows as unknown instead of failing to join.
	cx.Effect(func() {
		p := parsed.Get()
		isOpen := open.Get()
		cx.Untrack(func() {
			targetFetch.start(0, nil)
			if !isOpen || !p.hasTarget || a.matrix == nil {
				return
			}
			t := p.target
			key := t.key()
			if preview.GetUntracked().key == key {
				return
			}
			preview.Set(palettePreview{})
			targetFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				if t.user != "" {
					u, err := a.matrix.LookupUser(ctx, t.user)
					if err == nil {
						post(func() { preview.Set(palettePreview{key: key, user: &u}) })
					}
					return
				}
				room, err := a.matrix.GetRoomSummary(ctx, t.room, t.via)
				if err == nil {
					post(func() { preview.Set(palettePreview{key: key, room: room}) })
				}
			})
		})
	})

	commandRef := new(base.CommandRef)
	closeDialog := func() {
		open.Set(false)
		scopes.Set(nil)
		query.Set("")
		a.globalSearchMode.Set(paletteAll)
		serverDraft.Set("")
		addingServer.Set(false)
		network.Set(matrix.DirectoryNetworkFilter{})
		networks.Set(nil)
		preview.Set(palettePreview{})
		joining.Set("")
	}
	directoryVia := func() []string {
		if srv := server.GetUntracked(); srv != "" {
			return []string{srv}
		}
		return nil
	}
	// join joins target through the server whose directory is searched,
	// showing progress on the row rowID.
	join := func(rowID, target, name string, isSpace bool) {
		if joining.GetUntracked() != "" || a.matrix == nil {
			return
		}
		joining.Set(rowID)
		via := directoryVia()
		svc := a.matrix
		go func() {
			rid, err := svc.JoinRoom(context.Background(), target, via)
			// A room that takes requests to join refuses the join itself:
			// show its details, where the user can ask to join.
			knock := false
			if errors.Is(err, mautrix.MForbidden) {
				reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				summary, sumErr := svc.GetRoomSummary(reqCtx, target, via)
				cancel()
				knock = sumErr == nil && summary != nil && matrix.JoinRuleAllowsKnock(summary.JoinRule)
			}
			cx.Post(func() {
				if joining.GetUntracked() != rowID {
					return
				}
				joining.Set("")
				if knock {
					closeDialog()
					a.openUnjoinedDetails(cx, target, via)
					return
				}
				if err != nil {
					a.showErrorToast(err, locales.GlobalSearchJoinFailed(cx, name, formatMatrixError(locales.For(cx), err)))
					return
				}
				closeDialog()
				if isSpace {
					a.navigateSpace(rid)
				} else {
					a.navigateRoom(rid)
				}
				a.showToast(locales.ModalJoinedTarget(cx, name))
			})
		}()
	}
	scopeScroll := new(core.Ref)
	addScope := func(ref searchScopeRef) {
		a.globalSearchMode.Set(paletteMessages)
		refs := scopes.GetUntracked()
		if !slices.Contains(refs, ref) {
			scopes.Set(append(slices.Clone(refs), ref))
			cx.Post(func() { scopeScroll.ScrollToEnd(false) })
		}
	}
	removeScope := func(ref searchScopeRef) {
		refs := scopes.GetUntracked()
		if i := slices.Index(refs, ref); i >= 0 {
			scopes.Set(slices.Delete(slices.Clone(refs), i, i+1))
		}
		commandRef.Focus()
	}
	narrowTo := func(m paletteMode) func() {
		return func() {
			if m != paletteMessages {
				scopes.Set(nil)
			}
			a.globalSearchMode.Set(m)
			commandRef.Focus()
		}
	}
	findActions := func(text string) []paletteAction {
		return []paletteAction{
			{id: "find-public", label: locales.GlobalSearchFindPublic(cx, text), icon: lucide.Compass, keepOpen: true, run: narrowTo(paletteRooms)},
			{id: "find-people", label: locales.GlobalSearchFindPeople(cx, text), icon: lucide.Users, keepOpen: true, run: narrowTo(palettePeople)},
			{id: "find-messages", label: locales.GlobalSearchFindMessages(cx, text), icon: lucide.MessageSquare, keepOpen: true, run: narrowTo(paletteMessages)},
		}
	}

	// rowsByID are the rows behind the palette's items.
	rowsByID := map[string]paletteRow{}
	items := core.NewMemoFunc(cx, func() []base.CommandItem {
		_ = a.rev.Get()
		if !open.Get() {
			return nil
		}
		p := parsed.Get()
		searchingMsgs := p.searchingMessages()
		in := paletteInput{mode: p.mode, text: p.text, msg: p.msg, directory: directory.Get(), people: peopleStatus.Get()}
		if p.hasTarget {
			t := p.target
			in.target = &t
			if pv := preview.Get(); pv.key == t.key() {
				in.preview, in.targetUser = pv.room, pv.user
			}
		}
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil {
					in.rooms = append(in.rooms, *r)
				}
			}
			if p.msg.editing != nil && p.msg.editing.kind == messageFilterRoom {
				for _, lr := range st.LeftRooms {
					if lr != nil && !lr.IsSpace {
						in.leftRooms = append(in.leftRooms, lr.Room)
					}
				}
			}
			if (!searchingMsgs && p.mode == paletteAll) || p.mode == palettePeople {
				in.local = localPeopleMatching(st, p.text, paletteJoinedLimit)
			}
		})
		if f := people.Get(); f != nil {
			in.found = *f
		}
		if pg := page.Get(); pg != nil {
			in.public, in.publicNext = pg.rooms, pg.next != ""
		}
		if searchingMsgs && p.msg.editing == nil {
			in.hits = messages.hits.Get()
			in.hitsNext = messages.next.Get() != ""
			in.messages = paletteStatus{loading: messages.loading.Get(), err: messages.errText.Get()}
		}
		if p.mode == paletteCommands || (!searchingMsgs && p.mode == paletteAll && p.text != "") {
			in.commands = matchPaletteActions(a.paletteCommands(cx), p.text)
			in.settings = matchPaletteActions(a.paletteSettings(cx), p.text)
		}
		if !searchingMsgs && p.mode == paletteAll && p.text != "" {
			in.find = findActions(p.text)
		}
		rows := paletteRows(in)
		byID := make(map[string]paletteRow, len(rows))
		out := make([]base.CommandItem, 0, len(rows))
		for _, r := range rows {
			byID[r.id()] = r
			out = append(out, a.paletteItem(cx, r, joining.Get))
		}
		rowsByID = byID
		return out
	}, nil)

	onSelect := func(itemID string) {
		r, ok := rowsByID[itemID]
		if !ok {
			return
		}
		switch r.kind {
		case paletteRoomRow:
			closeDialog()
			switch {
			case r.room.IsSpace:
				a.navigateSpace(r.room.ID)
			case r.target.event != "":
				a.navigateRoom(r.room.ID)
				a.jumpToMessage(r.room.ID, r.target.event)
			default:
				a.openRoom(r.room.ID)
			}
		case palettePublicRow:
			d := r.public
			if d.Joined {
				closeDialog()
				if d.IsSpace {
					a.navigateSpace(d.RoomID)
				} else {
					a.openRoom(d.RoomID)
				}
				return
			}
			target := string(d.RoomID)
			if d.Alias != "" {
				target = string(d.Alias)
			}
			if matrix.JoinRuleAllowsKnock(d.JoinRule) {
				via := directoryVia()
				closeDialog()
				a.openUnjoinedDetails(cx, target, via)
				return
			}
			join(itemID, target, publicRoomName(d), d.IsSpace)
		case paletteTargetRow:
			via := r.target.via
			if len(via) == 0 && mode() == paletteRooms {
				via = directoryVia()
			}
			closeDialog()
			a.openUnjoinedDetails(cx, r.target.room, via)
		case paletteFilterRow:
			p := parsed.GetUntracked()
			if e := p.msg.editing; e != nil {
				q := query.GetUntracked()
				addScope(searchScopeRef{kind: e.kind, roomID: r.room.ID})
				query.Set(q[:e.start] + q[e.end:])
				commandRef.Focus()
			}
		case paletteUserRow:
			closeDialog()
			a.openUserDetails(cx, r.user.UserID, "")
		case paletteHitRow:
			closeDialog()
			a.openSearchHit(r.hit)
		case paletteActionRow:
			if !r.action.keepOpen {
				closeDialog()
			}
			r.action.run()
			if r.action.keepOpen {
				commandRef.Focus()
			}
		case paletteMoreRow:
			if r.section == paletteSectionPublic {
				if pg := page.GetUntracked(); pg != nil && pg.next != "" {
					p := parsed.GetUntracked()
					loadDirectory(p.text, server.GetUntracked(), network.GetUntracked(), kind.GetUntracked(), pg.next, 0)
				}
				return
			}
			messages.more()
		}
	}

	var composing bool
	editQuery := func(q string) {
		if a.globalSearchMode.GetUntracked() == paletteAll {
			if m, body := splitPalettePrefix(q); m != paletteAll {
				a.globalSearchMode.Set(m)
				q = body
			}
		}
		if m := a.globalSearchMode.GetUntracked(); (m == paletteAll || m == paletteMessages) && strings.HasSuffix(q, " ") {
			if ref, start, ok := a.completedMessageScope(q); ok {
				addScope(ref)
				q = q[:start]
			}
		}
		query.Set(q)
	}
	command := base.Command{
		Items:    items.Get,
		NoFilter: true,
		Query:    func() *string { q := query.Get(); return &q },
		OnQueryChange: func(q string) {
			if composing {
				query.Set(q)
			} else {
				editQuery(q)
			}
		},
		PlaceholderFunc: func() string {
			p := parsed.Get()
			if p.searchingMessages() {
				return locales.GlobalSearchMessagesPlaceholder(cx)
			}
			switch p.mode {
			case paletteRooms:
				return locales.GlobalSearchRoomsPlaceholder(cx)
			case palettePeople:
				return locales.GlobalSearchPeoplePlaceholder(cx)
			case paletteCommands:
				return locales.GlobalSearchCommandsPlaceholder(cx)
			default:
				return locales.GlobalSearchPlaceholder(cx)
			}
		},
		SearchLabelFunc: func() string { return locales.GlobalSearchTitle(cx) },
		AutoFocus:       true,
		NoSeparator:     true,
		Ref:             commandRef,
		OnSelect:        onSelect,
		OnCancel:        closeDialog,
		TestID:          "global-search",
		Style:           core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Direction: core.Column},
		SearchBarStyleFunc: func() core.Style {
			return core.Style{
				FlexShrink:  core.NoShrink,
				Height:      core.Pt(52),
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         10,
				Padding:     core.Edges{Left: 18, Right: 52},
				Borders:     core.Edges{Bottom: 1},
				BorderColor: a.roles().Hairline,
			}
		},
		SearchPrefix: core.Group{core.Icon{
			SVG: lucide.Search(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 16, Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
			},
		}, a.searchScopePills(scopeScroll, removeScope, closeDialog)},
		SearchField: func(in core.Input) core.Node {
			in.TestID = "global-search-input"
			composing = false
			onComposition := in.OnCompositionChange
			in.OnCompositionChange = func(e core.Composition) {
				composing = e.Composing
				onComposition(e)
				if !composing {
					editQuery(query.GetUntracked())
				}
			}
			in.OnKeyPress = func(key string) {
				if key == "Backspace" && !composing && query.GetUntracked() == "" {
					if refs := scopes.GetUntracked(); len(refs) > 0 {
						removeScope(refs[len(refs)-1])
					} else {
						a.globalSearchMode.Set(paletteAll)
					}
				}
			}
			in.StyleFunc = func() core.Style {
				p := a.roles()
				return core.Style{
					FlexGrow:         1,
					FlexShrink:       core.Shrink(1),
					MinWidth:         core.Pt(96),
					Padding:          core.All(0),
					BorderWidth:      0,
					Background:       core.Transparent,
					FontSize:         15,
					Color:            p.Text,
					PlaceholderColor: p.TextMuted,
					CaretColor:       p.Accent,
					SelectionColor:   p.Selection,
				}
			}
			return in
		},
		ListStyle: core.Style{FlexGrow: 1, Padding: core.Edges{Left: 8, Top: 4, Right: 8, Bottom: 8}},
		ItemStyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Padding:      edgesXY(8, 6),
				CornerRadius: 8,
				Cursor:       core.CursorPointer,
				Focus:        &core.Style{Background: a.roles().Active},
				Disabled:     &core.Style{Cursor: core.CursorDefault},
			}
		},
		GroupStyle: core.Style{Padding: core.Edges{Left: 8, Top: 10, Right: 8, Bottom: 4}},
		RenderGroup: func(g base.CommandGroup) core.Node {
			return core.Text{
				Content:  g.Heading,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, FontWeight: core.FontWeightBold, Color: a.roles().TextMuted}
				},
			}
		},
		RenderItem: func(e base.CommandEntry) core.Node {
			r := rowsByID[e.ID]
			switch r.kind {
			case paletteStatusRow:
				return a.paletteStatusContent(cx, r)
			case paletteHitRow:
				hit := r.hit
				return core.Func(func(cx *core.Scope) core.Node {
					return a.searchHitRow(cx, func() state.SearchHit { return hit }, func() bool { return len(msgScope.Get().rooms) != 1 })
				})
			}
			return a.paletteRowContent(e)
		},
		Empty: core.View{
			Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.GlobalSearchNoResults(cx) },
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, Color: a.roles().TextMuted}
					},
				},
			},
		},
	}

	modeOptions := make([]adwToggleOption, 0, len(paletteModes))
	for _, m := range paletteModes {
		modeOptions = append(modeOptions, adwToggleOption{
			LabelFunc: func() string { return paletteModeLabel(cx, m) },
			Active:    func() bool { return mode() == m },
			OnPress:   narrowTo(m),
		})
	}

	paletteReady := func() bool {
		var ready bool
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { ready = st.Account.LoggedIn && st.Account.Verified })
		}
		return ready && a.startupState.GetUntracked() == "ready" && !a.addingAccount.GetUntracked()
	}
	togglePalette := func(target paletteMode) {
		if open.GetUntracked() {
			if target == paletteCommands && parsed.GetUntracked().mode != paletteCommands {
				narrowTo(paletteCommands)()
				return
			}
			closeDialog()
			return
		}
		if paletteReady() {
			a.openGlobalSearchIn(target)
		}
	}
	toggleMessageSearch := func() {
		rid := id.RoomID("")
		if a.selectedRoom != nil {
			rid = a.selectedRoom.GetUntracked()
		}
		if open.GetUntracked() {
			p := parsed.GetUntracked()
			if !p.searchingMessages() {
				if p.text == "" && rid != "" {
					a.openRoomMessageSearch(rid)
					commandRef.Focus()
					return
				}
				narrowTo(paletteMessages)()
				return
			}
			closeDialog()
			return
		}
		if paletteReady() {
			a.openRoomMessageSearch(rid)
		}
	}
	bindPaletteKeys := func(s *core.Scope) {
		for _, b := range []struct {
			key  string
			mode paletteMode
		}{
			{"mod+k", paletteAll},
			{"mod+p", paletteAll},
			{"mod+shift+p", paletteCommands},
		} {
			s.OnKeyWith(b.key, core.KeyOptions{When: core.KeyAlways}, func() {
				togglePalette(b.mode)
			})
		}
		s.OnKeyWith("mod+f", core.KeyOptions{When: core.KeyAlways}, toggleMessageSearch)
	}
	// Root-level binding opens when no modal covers the window; the inner modal
	// binding handles toggling closed while the palette itself is open.
	bindPaletteKeys(cx)

	return a.adwPopup(cx, adwPopupSpec{
		Open: open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) {
			if !isOpen {
				closeDialog()
			}
		},
		LabelFunc: func() string { return locales.GlobalSearchTitle(cx) },
		Width:     600,
		Height:    520,
		Immersive: true,
		Body: []core.Node{core.Func(func(modalCx *core.Scope) core.Node {
			bindPaletteKeys(modalCx)
			return command
		}), core.View{
			// The bar wraps instead of clipping where the window is narrow.
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					Wrap:           core.Wrap,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
					Padding:        edgesXY(12, 8),
					Borders:        core.Edges{Top: 1},
					BorderColor:    a.roles().Hairline,
				}
			},
			Children: []core.Node{
				a.adwInlineToggleGroup(cx, func() string { return locales.GlobalSearchTitle(cx) }, modeOptions...),
				core.Show{
					When: func() bool { return mode() == paletteRooms },
					Then: func(cx *core.Scope) core.Node {
						return a.paletteDirectoryControls(cx, server, serverDraft, addingServer, savedServers.Get, saveServers, kind, network, networks.Get)
					},
				},
				core.Show{
					When: func() bool { return parsed.Get().searchingMessages() },
					Then: func(cx *core.Scope) core.Node {
						label := func() string {
							if onServer.Get() {
								return locales.ModalSearchTabServer(cx)
							}
							return locales.ModalSearchTabLocal(cx)
						}
						return a.adwDropdownMenu(core.Style{}, core.AlignEnd, func() string { return locales.GlobalSearchMessageSource(cx) }, "global-search-source", a.paletteMenuTrigger(label),
							a.adwContextMenuRadioItemFunc(nil, func() string { return locales.ModalSearchTabLocal(cx) }, func() bool { return !onServer.Get() }, func() { onServer.Set(false) }),
							a.adwContextMenuRadioItemFunc(nil, func() string { return locales.ModalSearchTabServer(cx) }, onServer.Get, func() { onServer.Set(true) }),
						)
					},
				},
			}}},
	})
}

func paletteModeLabel(cx *core.Scope, m paletteMode) string {
	switch m {
	case paletteRooms:
		return locales.GlobalSearchScopeRooms(cx)
	case palettePeople:
		return locales.GlobalSearchScopePeople(cx)
	case paletteCommands:
		return locales.GlobalSearchScopeCommands(cx)
	case paletteMessages:
		return locales.GlobalSearchScopeMessages(cx)
	}
	return locales.GlobalSearchModeAll(cx)
}

func paletteHeading(cx *core.Scope, s paletteSection) string {
	switch s {
	case paletteSectionRecent:
		return locales.GlobalSearchRecent(cx)
	case paletteSectionRooms:
		return locales.GlobalSearchScopeRooms(cx)
	case paletteSectionSpaces:
		return locales.GlobalSearchSpaces(cx)
	case paletteSectionJoined:
		return locales.GlobalSearchJoined(cx)
	case paletteSectionPublic:
		return locales.GlobalSearchPublic(cx)
	case paletteSectionPeople:
		return locales.GlobalSearchScopePeople(cx)
	case paletteSectionMentions:
		return locales.ModalRecentMentions(cx)
	case paletteSectionMessages:
		return locales.GlobalSearchScopeMessages(cx)
	case paletteSectionCommands:
		return locales.GlobalSearchScopeCommands(cx)
	case paletteSectionSettings:
		return locales.GlobalSearchSettings(cx)
	case paletteSectionFind:
		return locales.GlobalSearchTitle(cx)
	}
	return ""
}

// paletteItem is the palette's item for r. joining is the ID of the row
// being joined.
func (a *App) paletteItem(cx *core.Scope, r paletteRow, joining func() string) base.CommandItem {
	item := base.CommandItem{ID: r.id(), Group: paletteHeading(cx, r.section)}
	avatar := func(mxc id.ContentURIString, abbr string, color int, square bool) core.Node {
		radius := core.Points(999)
		if square {
			radius = 8
		}
		return core.Func(func(cx *core.Scope) core.Node {
			return a.adwAvatar(cx, func() id.ContentURIString { return mxc }, func() string { return abbr }, func() int { return color }, 32, radius, 13)
		})
	}
	join := func(parts ...string) string {
		return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
	}
	switch r.kind {
	case paletteRoomRow, paletteFilterRow:
		item.Label = r.room.Name
		if item.Label == "" {
			item.Label = string(r.room.ID)
		}
		item.Description = forwardRoomSubtitle(r.room)
		if r.room.IsSpace {
			item.Description = join(locales.GlobalSearchSpace(cx), string(r.room.CanonicalAlias))
		} else if r.left {
			item.Description = join(locales.SidebarLeftRooms(cx), item.Description)
		}
		item.Leading = avatar(r.room.AvatarMXC, r.room.Abbr, r.room.ColorIndex, r.room.IsSpace)
	case palettePublicRow:
		d := r.public
		item.Label = publicRoomName(d)
		space := ""
		if d.IsSpace {
			space = locales.GlobalSearchSpace(cx)
		}
		item.Description = join(space, string(d.Alias), locales.MembersCount(cx, d.Members))
		item.Leading = avatar(d.AvatarMXC, state.AbbrFor(item.Label), state.ColorIndexFor(string(d.RoomID)), d.IsSpace)
		rowID := item.ID
		item.Trailing = a.paletteJoinSlot(func() bool { return joining() == rowID })
	case paletteTargetRow:
		item.Label = r.target.room
		item.Description = locales.GlobalSearchRoomAddress(cx)
		item.Leading = avatar("", state.AbbrFor(r.target.room), state.ColorIndexFor(r.target.room), false)
		if p := r.preview; p != nil {
			item.Label = p.Name
			space := ""
			if p.IsSpace {
				space = locales.GlobalSearchSpace(cx)
			}
			item.Description = join(space, r.target.room, locales.MembersCount(cx, p.NumJoinedMembers))
			item.Leading = avatar(p.AvatarMXC, p.Abbr, p.ColorIndex, p.IsSpace)
		}
	case paletteUserRow:
		u := r.user
		item.Label = string(u.UserID)
		if u.DisplayName != "" {
			item.Label, item.Description = u.DisplayName, string(u.UserID)
		}
		item.Leading = avatar(u.AvatarMXC, state.AbbrFor(item.Label), state.ColorIndexFor(string(u.UserID)), false)
	case paletteHitRow:
		item.Label = r.hit.SenderName + ": " + r.hit.Body
	case paletteActionRow:
		item.Label = r.action.label
		item.Description = r.action.description
		item.Keywords = r.action.keywords
		item.Shortcut = r.action.shortcut
		if r.action.icon != nil {
			item.Icon = r.action.icon()
		}
		if c := r.action.checked; c != nil {
			item.Checked = *c
			item.Trailing = a.paletteCheck(*c)
		}
	case paletteMoreRow:
		item.Label = locales.GlobalSearchShowMore(cx)
		item.Icon = lucide.ChevronDown()
	case paletteStatusRow:
		item.Label = paletteStatusText(cx, r)
		item.Disabled = true
	}
	return item
}

// paletteStatusText says how the section of the status row r stands.
func paletteStatusText(cx *core.Scope, r paletteRow) string {
	switch {
	case r.status.err != "":
		return r.status.err
	case r.status.loading:
		return locales.ModalLoading(cx)
	}
	switch r.section {
	case paletteSectionPublic:
		return locales.GlobalSearchNoPublic(cx)
	case paletteSectionPeople:
		return locales.GlobalSearchNoPeople(cx)
	case paletteSectionMentions:
		return locales.ModalNoMentions(cx)
	}
	return locales.ModalNoMatchingMessages(cx)
}

func (a *App) paletteStatusContent(cx *core.Scope, r paletteRow) core.Node {
	var content core.Node
	if r.status.loading {
		content = nsui.Spinner{Size: 18, LineWidth: 2, Tint: func() core.Color { return a.roles().TextMuted }}
	} else {
		failed := r.status.err != ""
		text := paletteStatusText(cx, r)
		content = core.Text{
			Content:  text,
			MaxLines: 2,
			StyleFunc: func() core.Style {
				c := a.roles().TextMuted
				if failed {
					c = a.roles().Danger
				}
				return core.Style{FontSize: 13, Color: c, TextAlign: core.TextAlignCenter}
			},
		}
	}
	// The row keeps one height whether it loads or says why there is nothing.
	return core.View{
		Style:    core.Style{FlexGrow: 1, Height: core.Pt(44), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{content},
	}
}

// paletteCheck is the end of a row that switches something, marked while it
// is on.
func (a *App) paletteCheck(on bool) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Show{
				When: func() bool { return on },
				Then: func(*core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: a.roles().Text}
						},
					}
				},
			},
		},
	}
}

// paletteJoinSlot is the end of a row that can be joined, which keeps its
// width so a join in progress moves nothing.
func (a *App) paletteJoinSlot(joining func() bool) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Show{
				When: joining,
				Then: func(*core.Scope) core.Node {
					return nsui.ProgressRing{
						Indeterminate: func() bool { return true },
						Size:          16,
						LineWidth:     1.8,
						Tint:          func() core.Color { return a.roles().TextSubtle },
					}
				},
			},
		},
	}
}

// paletteRowContent draws a palette row: its avatar or icon, its label over
// its description, then its end and its shortcut.
func (a *App) paletteRowContent(e base.CommandEntry) core.Node {
	var lead core.Node
	switch {
	case e.Leading != nil:
		lead = e.Leading
	case e.Icon != nil:
		icon := e.Icon
		lead = core.Icon{
			SVG: icon,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 16, Color: a.roles().TextSecondary}
			},
		}
	}
	text := []core.Node{
		core.Text{
			Content:       e.Label,
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeTail,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.roles().Text}
			},
		},
	}
	if e.Description != "" {
		text = append(text, core.Text{
			Content:       e.Description,
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeTail,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 12, Color: a.roles().TextMuted}
			},
		})
	}
	children := []core.Node{
		core.View{
			Style:    core.Style{Width: core.Pt(32), Height: core.Pt(32), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{lead},
		},
		core.View{
			Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
			Children: text,
		},
	}
	if e.Trailing != nil {
		children = append(children, e.Trailing)
	}
	if e.ShortcutLabel != "" {
		children = append(children, core.Text{
			Content:  e.ShortcutLabel,
			MaxLines: 1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.NoShrink, FontSize: 12, Color: a.roles().TextMuted}
			},
		})
	}
	return core.View{
		Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: children,
	}
}

// paletteMenuTrigger is the button of a menu in the palette's bar: what is
// picked and a chevron.
func (a *App) paletteMenuTrigger(label func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Height:       core.Pt(28),
				Padding:      core.Edges{Left: 10, Right: 6},
				CornerRadius: 6,
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: a.roles().Hover},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: a.roles().Text}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: a.roles().TextMuted}
				},
			},
		},
	}
}

// normalizeServerName turns a server typed by the user into its name,
// dropping a scheme and a trailing slash.
func normalizeServerName(s string) string {
	name := strings.TrimSpace(s)
	name = strings.TrimPrefix(strings.TrimPrefix(name, "https://"), "http://")
	return strings.TrimSuffix(name, "/")
}

// addServerName appends name to list unless list has it in any case.
func addServerName(list []string, name string) []string {
	if slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, name) }) {
		return list
	}
	return append(slices.Clone(list), name)
}

func removeServerName(list []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return strings.EqualFold(s, name) })
}

// ownServerName is the server part of the user's ID.
func (a *App) ownServerName() string {
	var uid id.UserID
	a.store.WithRLock(func(st *state.Store) { uid = st.Account.UserID })
	_, srv, _ := uid.Parse()
	return srv
}

// paletteDirectoryControls pick what the room directory lists: the kind of
// rooms and their network, and whose directory it is, the user's own
// server's, a saved one's or one typed in.
func (a *App) paletteDirectoryControls(
	cx *core.Scope,
	server, draft *core.Signal[string],
	adding *core.Signal[bool],
	saved func() []string,
	save func(func([]string) []string),
	kind *core.Signal[matrix.DirectoryKind],
	network *core.Signal[matrix.DirectoryNetworkFilter],
	networks func() []matrix.DirectoryNetwork,
) core.Node {
	own := a.ownServerName()
	others := func() []string {
		return slices.DeleteFunc(slices.Clone(saved()), func(s string) bool { return strings.EqualFold(s, own) })
	}
	submit := func(s string) {
		name := normalizeServerName(s)
		draft.Set("")
		adding.Set(false)
		if name == "" {
			return
		}
		if strings.EqualFold(name, own) {
			server.Set("")
			return
		}
		save(func(list []string) []string { return addServerName(list, name) })
		server.Set(name)
	}
	serverLabel := func() string {
		if s := server.Get(); s != "" {
			return s
		}
		return own
	}
	serverMenu := a.adwDropdownMenu(core.Style{}, core.AlignEnd, func() string { return locales.GlobalSearchServer(cx) }, "global-search-server-menu", a.paletteMenuTrigger(serverLabel),
		a.adwContextMenuRadioItemFunc(nil, func() string { return own }, func() bool { return server.Get() == "" }, func() { server.Set("") }),
		core.Each(others, func(s string) string { return s }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
			return a.adwContextMenuRadioItemFunc(nil, item, func() bool { return server.Get() == item() }, func() { server.Set(item()) })
		}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.GlobalSearchAddServer(cx) }, func() { adding.Set(true) }),
		core.Show{
			When: func() bool { return server.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuDestructiveItemFunc(lucide.X, func() string { return locales.GlobalSearchRemoveServer(cx, server.Get()) }, func() {
					name := server.GetUntracked()
					save(func(list []string) []string { return removeServerName(list, name) })
					server.Set("")
				})
			},
		},
	)
	kindLabel := func(k matrix.DirectoryKind) string {
		switch k {
		case matrix.DirectoryRoomsOnly:
			return locales.GlobalSearchScopeRooms(cx)
		case matrix.DirectorySpacesOnly:
			return locales.GlobalSearchSpaces(cx)
		}
		return locales.GlobalSearchKindAll(cx)
	}
	networkLabel := func() string {
		n := network.Get()
		switch {
		case n.All:
			return locales.GlobalSearchNetworkAll(cx)
		case n.InstanceID != "":
			for _, d := range networks() {
				if d.InstanceID == n.InstanceID {
					return d.Desc
				}
			}
		}
		return ""
	}
	filterLabel := func() string {
		if n := networkLabel(); n != "" {
			return kindLabel(kind.Get()) + " · " + n
		}
		return kindLabel(kind.Get())
	}
	kindItem := func(k matrix.DirectoryKind) core.Node {
		return a.adwContextMenuRadioItemFunc(nil, func() string { return kindLabel(k) }, func() bool { return kind.Get() == k }, func() { kind.Set(k) })
	}
	// Another server's directory can list every network, but only the
	// user's own names its bridged networks.
	ownNetworks := func() []matrix.DirectoryNetwork {
		if server.Get() != "" {
			return nil
		}
		return networks()
	}
	filterMenu := a.adwDropdownMenu(core.Style{}, core.AlignEnd, func() string { return locales.GlobalSearchFilter(cx) }, "global-search-filter", a.paletteMenuTrigger(filterLabel),
		kindItem(matrix.DirectoryAnyKind),
		kindItem(matrix.DirectoryRoomsOnly),
		kindItem(matrix.DirectorySpacesOnly),
		core.Show{
			When: func() bool { return server.Get() != "" || len(networks()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{Children: []core.Node{
					a.adwContextMenuSeparator(),
					a.adwContextMenuHeading(func() string { return locales.GlobalSearchNetwork(cx) }),
					a.adwContextMenuRadioItemFunc(nil, func() string { return locales.GlobalSearchNetworkMatrix(cx) },
						func() bool { return network.Get() == matrix.DirectoryNetworkFilter{} }, func() { network.Set(matrix.DirectoryNetworkFilter{}) }),
					a.adwContextMenuRadioItemFunc(nil, func() string { return locales.GlobalSearchNetworkAll(cx) },
						func() bool { return network.Get() == matrix.DirectoryNetworkFilter{All: true} }, func() { network.Set(matrix.DirectoryNetworkFilter{All: true}) }),
					core.Each(func() []networkMenuEntry { return networkMenuEntries(ownNetworks()) }, networkMenuEntry.key,
						func(cx *core.Scope, item func() networkMenuEntry, _ func() int) core.Node {
							if e := item(); e.heading != "" {
								return core.View{Children: []core.Node{
									a.adwContextMenuSeparator(),
									a.adwContextMenuHeading(func() string { return item().heading }),
								}}
							}
							return a.adwContextMenuRadioItemFunc(nil, func() string { return item().network.Desc },
								func() bool { return network.Get().InstanceID == item().network.InstanceID },
								func() {
									network.Set(matrix.DirectoryNetworkFilter{InstanceID: item().network.InstanceID, Protocol: item().network.Protocol})
								})
						}),
				}}
			},
		},
	)
	draftRef := new(core.Ref)
	return core.Show{
		When: adding.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					core.View{
						NoFocus: true,
						OnPress: func(core.PressEvent) { draftRef.Focus() },
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Width:        core.Pt(180),
								Height:       core.Pt(28),
								Padding:      edgesXY(8, 0),
								CornerRadius: 6,
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Background:   p.Field,
								BorderWidth:  1,
								BorderColor:  p.Hairline,
								FocusWithin:  &core.Style{BorderColor: p.Accent},
							}
						},
						Children: []core.Node{
							core.Input{
								Ref:             draftRef,
								AutoFocus:       true,
								TestID:          "global-search-server",
								Value:           draft.Get,
								PlaceholderFunc: func() string { return locales.GlobalSearchOtherServer(cx) },
								OnChange:        func(s string) { draft.Set(s) },
								OnSubmit:        submit,
								StyleFunc: func() core.Style {
									return core.Style{FlexGrow: 1, FontSize: 13, Color: a.roles().Text}
								},
							},
						},
					},
					a.adwIconButtonFunc(cx, func() *core.SVG { return lucide.X() }, func() string { return locales.CommonCancel(cx) }, nil, func() {
						draft.Set("")
						adding.Set(false)
					}),
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{filterMenu, serverMenu},
			}
		},
	}
}

// mergeDirectoryRooms lists first then the rooms of rest it lacks.
func mergeDirectoryRooms(first, rest []matrix.DirectoryRoom) []matrix.DirectoryRoom {
	if len(first) == 0 {
		return rest
	}
	out := slices.Clone(first)
	for _, r := range rest {
		if !slices.ContainsFunc(first, func(f matrix.DirectoryRoom) bool { return f.RoomID == r.RoomID }) {
			out = append(out, r)
		}
	}
	return out
}

// mergeDirectoryUsers lists first then the users of rest it lacks.
func mergeDirectoryUsers(first, rest []matrix.DirectoryUser) []matrix.DirectoryUser {
	out := first
	for _, u := range rest {
		if !slices.ContainsFunc(first, func(f matrix.DirectoryUser) bool { return f.UserID == u.UserID }) {
			out = append(out, u)
		}
	}
	return out
}

// networkMenuEntry is one row of the network menu: a protocol heading, or a
// network to pick when heading is empty.
type networkMenuEntry struct {
	heading string
	network matrix.DirectoryNetwork
}

// networkMenuEntries groups networks, which come sorted by protocol, under
// a heading per protocol.
func networkMenuEntries(networks []matrix.DirectoryNetwork) []networkMenuEntry {
	var out []networkMenuEntry
	for i, n := range networks {
		if i == 0 || networks[i-1].Protocol != n.Protocol {
			out = append(out, networkMenuEntry{heading: n.Protocol})
		}
		out = append(out, networkMenuEntry{network: n})
	}
	return out
}

func (e networkMenuEntry) key() string {
	if e.heading != "" {
		return "heading:" + e.heading
	}
	return "network:" + e.network.InstanceID
}
