// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const globalSearchDebounce = 300 * time.Millisecond

type paletteSearch struct {
	plan     func() searchPlan
	scope    func() messageScope
	msgOrder *core.Signal[matrix.SearchOrder]
	rows     func() []paletteRow
	more     func(paletteSection)
}

func (s paletteSearch) queryPrefix(q string) (paletteMode, bool) {
	for _, prefix := range []paletteMode{paletteRooms, palettePeople, paletteCommands} {
		if q == prefix.prefix() && s.plan().allowsPrefix(prefix) {
			return prefix, true
		}
	}
	return paletteAll, false
}

func (a *App) newPaletteSearch(cx *core.Scope, clearCommandPrefix, openDirectory func()) paletteSearch {
	open := a.globalSearchOpen
	blocks := a.globalSearchBlocks
	mode := a.globalSearchMode
	query := a.globalSearchQuery
	plan := core.NewMemoFunc(cx, func() searchPlan {
		if !open.Get() {
			return searchPlan{}
		}
		return paletteInput{mode: mode.Get(), blocks: blocks.Get(), text: query.Get()}.plan()
	}, nil)
	threePID := a.paletteThreePIDLookup(cx, plan.Get)
	scope := core.NewMemoFunc(cx, func() messageScope {
		p := plan.Get()
		if !p.rooms && !p.members && !p.messages {
			return messageScope{}
		}
		if p.space != "" && p.room == "" {
			a.observeRoomList()
		}
		return p.scope(a.store)
	}, messageScope.equal)

	// The order of the messages found starts as newest first each time the
	// palette opens.
	msgOrder := core.NewSignal(cx, matrix.SearchNewest)
	cx.Effect(func() {
		if !open.Get() {
			cx.Untrack(func() { msgOrder.Set(matrix.SearchNewest) })
		}
	})
	messages := a.newMessageSearch(cx, plan.Get, scope.Get, msgOrder.Get)
	directory := a.newDirectorySearch(cx, plan.Get)
	people := a.palettePeopleSearch(cx, plan.Get)
	target := a.paletteTargetLookup(cx, plan.Get)

	local := core.NewMemoFunc(cx, func() paletteInput {
		p := plan.Get()
		var in paletteInput
		if p.rooms || p.members {
			a.observeMembers()
			a.observeAccountState()
			sc := scope.Get()
			withRoomListStore(a, func(st *state.Store) { p.collectLocal(st, sc, &in) })
		}
		return in
	}, nil)

	rows := func() []paletteRow {
		p := plan.Get()
		in := local.Get()
		if p.commands {
			in.commands = a.matchPaletteCommands(cx, p, clearCommandPrefix)
		}
		if p.settings {
			in.settings = matchPaletteActions(a.paletteSettings(cx), p.text)
		}
		if p.offerDirectory {
			in.publicAct = &paletteAction{
				id:       "public-rooms",
				label:    locales.GlobalSearchPublicRoomsAction(cx),
				icon:     lucide.Search,
				keepOpen: true,
				run:      openDirectory,
			}
		}
		if p.target != nil {
			in.preview, in.targetUser = target()
		}
		if p.people {
			in.found, in.people = people()
			in.threePID = a.threePIDRows(cx, threePID())
		}
		if p.public {
			page := directory.page.Get()
			in.public, in.publicNext = page.Rooms, page.NextBatch != ""
			in.directory = paletteStatus{loading: directory.loading.Get(), err: directory.errText.Get()}
		}
		if p.messages {
			in.hits, in.hitsNext = messages.hits.Get(), messages.next.Get() != ""
			in.messages = paletteStatus{loading: messages.loading.Get(), err: messages.errText.Get()}
		}
		return p.rows(in)
	}
	return paletteSearch{
		plan:     plan.Get,
		scope:    scope.Get,
		msgOrder: msgOrder,
		rows:     rows,
		more: func(section paletteSection) {
			if section == paletteSectionPublic {
				directory.more()
			} else {
				messages.more()
			}
		},
	}
}

func (a *App) matchPaletteCommands(cx *core.Scope, p searchPlan, clearCommandPrefix func()) []paletteAction {
	// Guest and read-only checks in the command builders read the
	// global revision. Follow the command inputs instead of every sync.
	_ = a.accountRev.Get()
	if len(p.blocks) == 0 {
		_ = a.selectedRoom.Get()
		_ = a.notifyPermission.Get()
		_ = a.notifyPrefs.Get()
	}
	_ = locales.For(cx)
	commands := core.Untracked(cx, func() []paletteAction {
		return a.paletteCommandsFor(cx, p.blocks, clearCommandPrefix)
	})
	return matchPaletteActions(commands, p.text)
}

// Prefix matches come first. Include the signed-in user even if the room's
// member list is incomplete.
func roomMembersMatching(st *state.Store, scope messageScope, query string, limit int) []matrix.DirectoryUser {
	q := strings.ToLower(query)
	if scope.filtered && len(scope.rooms) == 0 {
		return nil
	}
	seen := make(map[id.UserID]bool)
	var prefix, other []matrix.DirectoryUser
	visitMember := func(uid id.UserID, name string, avatar id.ContentURIString) {
		if uid == "" || seen[uid] {
			return
		}
		lowerName := strings.ToLower(name)
		uidLower := strings.ToLower(string(uid))
		u := matrix.DirectoryUser{UserID: uid, DisplayName: state.NameBesideUserID(name, uid), AvatarMXC: avatar}
		switch {
		case strings.HasPrefix(lowerName, q), strings.HasPrefix(uidLower, q), strings.HasPrefix(strings.TrimPrefix(uidLower, "@"), q):
			prefix = append(prefix, u)
		case strings.Contains(lowerName, q), strings.Contains(uidLower, q):
			other = append(other, u)
		default:
			return
		}
		seen[uid] = true
	}
	visit := func(members []state.Member) {
		for _, m := range members {
			visitMember(m.UserID, m.DisplayName, m.AvatarMXC)
		}
	}
	if scope.filtered {
		for _, rid := range scope.rooms {
			visit(st.Members[rid])
		}
	} else {
		for _, members := range st.Members {
			visit(members)
		}
	}
	visitMember(st.Account.UserID, st.Account.DisplayName, st.Account.AvatarMXC)
	byName := func(x, y matrix.DirectoryUser) int {
		if c := strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName)); c != 0 {
			return c
		}
		return strings.Compare(string(x.UserID), string(y.UserID))
	}
	slices.SortFunc(prefix, byName)
	slices.SortFunc(other, byName)
	out := append(prefix, other...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (plan searchPlan) collectLocal(st *state.Store, scope messageScope, in *paletteInput) {
	if plan.members {
		in.local = roomMembersMatching(st, scope, plan.text, paletteJoinedLimit)
	}
	if !plan.rooms {
		return
	}
	visit := func(room *state.Room) {
		if room == nil || st.HiddenByUpgradeLocked(room) || room.IsSpace && (scope.filtered || plan.sender != "") {
			return
		}
		if plan.sender != "" && room.DMUserID != plan.sender && !slices.ContainsFunc(st.Members[room.ID], func(member state.Member) bool {
			return member.UserID == plan.sender
		}) {
			return
		}
		in.rooms = append(in.rooms, *room)
	}
	if scope.filtered {
		for _, rid := range scope.rooms {
			visit(st.Rooms[rid])
		}
	} else {
		for _, room := range st.Rooms {
			visit(room)
		}
	}
}

// paletteFetch runs one kind of remote search of the palette, which a newer
// one replaces.
type paletteFetch struct {
	cx       *core.Scope
	gen      uint64
	debounce *scopeTimer
	cancel   context.CancelFunc
}

func newPaletteFetch(cx *core.Scope) *paletteFetch {
	f := &paletteFetch{cx: cx}
	cx.Cleanup(func() { f.start(0, nil) })
	return f
}

func (f *paletteFetch) start(delay time.Duration, run func(ctx context.Context, post func(func()))) {
	if f.debounce != nil {
		f.debounce.Cancel()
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
	if f.debounce == nil {
		f.debounce = newScopeTimer(f.cx)
	}
	f.debounce.After(delay, func() {
		go run(ctx, post)
	})
}

type directorySearch struct {
	page    *core.Signal[matrix.DirectoryPage]
	loading *core.Signal[bool]
	errText *core.Signal[string]
	more    func()
}

func (a *App) newDirectorySearch(cx *core.Scope, plan func() searchPlan) directorySearch {
	page := core.NewSignalFunc(cx, matrix.DirectoryPage{}, nil)
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	fetch := newPaletteFetch(cx)
	load := func(svc *matrix.Service, text string, servers []string, previous matrix.DirectoryPage) {
		loading.Set(true)
		errText.Set("")
		delay := globalSearchDebounce
		if previous.NextBatch != "" || text == "" {
			delay = 0
		}
		fetch.start(delay, func(ctx context.Context, post func(func())) {
			next, err := svc.SearchDirectoryPage(ctx, text, servers, matrix.DirectoryNetworkFilter{}, previous)
			post(func() {
				loading.Set(false)
				if err != nil {
					page.Set(previous)
					errText.Set(locales.GlobalSearchPublicFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				page.Set(next)
			})
		})
	}

	servers := core.NewMemoFunc(cx, func() []string {
		if !plan().public {
			return nil
		}
		return a.accountSnapshot.Get().DirectoryServers
	}, slices.Equal[[]string])
	cx.Effect(func() {
		p := plan()
		configured := servers.Get()
		cx.Untrack(func() {
			if p.public && a.matrix != nil {
				load(a.matrix, p.text, configured, matrix.DirectoryPage{})
				return
			}
			fetch.start(0, nil)
			loading.Set(false)
			errText.Set("")
			page.Set(matrix.DirectoryPage{})
		})
	})
	more := func() {
		if previous := page.GetUntracked(); previous.NextBatch != "" && !loading.GetUntracked() && a.matrix != nil {
			load(a.matrix, plan().text, servers.Get(), previous)
		}
	}
	return directorySearch{page: page, loading: loading, errText: errText, more: more}
}

func (a *App) palettePeopleSearch(cx *core.Scope, plan func() searchPlan) func() ([]matrix.DirectoryUser, paletteStatus) {
	users := core.NewSignalFunc[[]matrix.DirectoryUser](cx, nil, nil)
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	fetch := newPaletteFetch(cx)
	cx.Effect(func() {
		p := plan()
		cx.Untrack(func() {
			svc := a.matrix
			if !p.people || svc == nil {
				fetch.start(0, nil)
				loading.Set(false)
				errText.Set("")
				users.Set(nil)
				return
			}
			loading.Set(true)
			errText.Set("")
			fetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				found, err := svc.SearchDirectoryUsers(ctx, p.text)
				post(func() {
					loading.Set(false)
					if err != nil {
						users.Set(nil)
						errText.Set(locales.GlobalSearchPeopleFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
						return
					}
					users.Set(found)
				})
			})
		})
	})
	return func() ([]matrix.DirectoryUser, paletteStatus) {
		return users.Get(), paletteStatus{loading: loading.Get(), err: errText.Get()}
	}
}

func (a *App) paletteTargetLookup(cx *core.Scope, plan func() searchPlan) func() (*state.SpaceChildRoom, *matrix.DirectoryUser) {
	targetPreview := core.NewSignal[*state.SpaceChildRoom](cx, nil)
	targetUser := core.NewSignal[*matrix.DirectoryUser](cx, nil)
	fetch := newPaletteFetch(cx)
	cx.Effect(func() {
		target := plan().target
		cx.Untrack(func() {
			targetPreview.Set(nil)
			targetUser.Set(nil)
			svc := a.matrix
			if target == nil || svc == nil {
				fetch.start(0, nil)
				return
			}
			fetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				if target.user != "" {
					if user, err := svc.LookupUser(ctx, target.user); err == nil {
						post(func() { targetUser.Set(&user) })
					}
				} else if preview, err := svc.GetRoomSummary(ctx, target.room, target.via); err == nil {
					post(func() { targetPreview.Set(preview) })
				}
			})
		})
	})
	return func() (*state.SpaceChildRoom, *matrix.DirectoryUser) {
		return targetPreview.Get(), targetUser.Get()
	}
}
