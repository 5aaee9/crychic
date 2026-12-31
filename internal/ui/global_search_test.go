// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newRedesignedSearchTestApp(t *testing.T) (*App, *nsgotest.App, *state.Store) {
	t.Helper()
	st := state.NewStore()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Account.DisplayName = "Me"
		s.Rooms["!space:example.org"] = &state.Room{
			ID: "!space:example.org", Name: "Engineering", IsSpace: true, SortingTimestamp: now,
		}
		s.Rooms["!pub:example.org"] = &state.Room{
			ID: "!pub:example.org", Name: "General", CanonicalAlias: "#general:example.org",
			IsEncrypted: false, SortingTimestamp: now.Add(-time.Minute),
		}
		s.Rooms["!priv:example.org"] = &state.Room{
			ID: "!priv:example.org", Name: "Secret Ops", IsEncrypted: true,
			SortingTimestamp: now.Add(-2 * time.Minute),
		}
		s.Rooms["!dm:example.org"] = &state.Room{
			ID: "!dm:example.org", Name: "Bob", DMUserID: "@bob:example.org", MemberCount: 2,
			IsEncrypted: false, SortingTimestamp: now.Add(-3 * time.Minute),
		}
		s.Rooms["!groupdm:example.org"] = &state.Room{
			ID: "!groupdm:example.org", Name: "Bob & Carol", DMUserID: "@bob:example.org", MemberCount: 3,
			IsEncrypted: false, SortingTimestamp: now.Add(-4 * time.Minute),
		}
		s.SpaceEdges["!space:example.org"] = []id.RoomID{"!pub:example.org"}
		s.Members["!pub:example.org"] = []state.Member{
			{UserID: "@me:example.org", DisplayName: "Me"},
			{UserID: "@alice:example.org", DisplayName: "Alice"},
			{UserID: "@bob:example.org", DisplayName: "Bob"},
		}
		s.Members["!priv:example.org"] = []state.Member{
			{UserID: "@me:example.org", DisplayName: "Me"},
			{UserID: "@carol:example.org", DisplayName: "Carol"},
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom("!pub:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)
	return a, app, st
}

func TestGlobalSearchPrefixBlocksAndDynamicFooterHints(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearch()
	app.Advance(0)

	// All three hints (# Rooms, @ People, / Commands) appear initially.
	app.Find("id:global-search-hint-rooms")
	app.Find("id:global-search-hint-users")
	app.Find("id:global-search-hint-commands")

	// Typing "#" activates the accent "#" prefix block and hides the # hint.
	app.Type("id:global-search-input", "#")
	app.Advance(0)
	if a.globalSearchMode.Get() != paletteRooms || a.globalSearchQuery.Get() != "" {
		t.Fatalf("after #: mode=%v query=%q", a.globalSearchMode.Get(), a.globalSearchQuery.Get())
	}
	pref := app.Find("id:global-search-prefix-block")
	if pref.Style.Background != a.roles().Accent {
		t.Fatalf("prefix block bg = %v, want Accent %v", pref.Style.Background, a.roles().Accent)
	}
	if app.Exists("id:global-search-hint-rooms") {
		t.Fatal("# hint should hide once # prefix is active")
	}
	app.Find("id:global-search-hint-users")
	app.Find("id:global-search-hint-commands")

	// Public rooms action appears as the last row in # mode.
	app.Find("text:Search public rooms…")

	// Backspace on empty query clears the prefix block back to paletteAll.
	app.Key("backspace")
	app.Advance(0)
	if a.globalSearchMode.Get() != paletteAll || app.Exists("id:global-search-prefix-block") {
		t.Fatalf("after backspace: mode=%v", a.globalSearchMode.Get())
	}
	app.Find("id:global-search-hint-rooms")

	// Typing "/" enters command mode and hides all 3 prefix hints.
	app.Type("id:global-search-input", "/")
	app.Advance(0)
	if a.globalSearchMode.Get() != paletteCommands {
		t.Fatalf("after /: mode=%v", a.globalSearchMode.Get())
	}
	if app.Exists("id:global-search-hint-rooms") || app.Exists("id:global-search-hint-users") || app.Exists("id:global-search-hint-commands") {
		t.Fatal("all prefix hints should hide in / command mode")
	}
	if app.Exists("id:global-search-footer") {
		t.Fatal("footer should be hidden when there is nothing to show")
	}
}

func TestGlobalSearchRoomAndUserComposableBlocksAndNearestCommands(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearch()
	app.Advance(0)

	// # -> type "General" -> Tab commits Room block (neutral fill, non-accent).
	app.Type("id:global-search-input", "#")
	app.Advance(0)
	app.Type("id:global-search-input", "General")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)

	blk := app.Find("id:global-search-block-room:!pub:example.org")
	if blk.Style.Background == a.roles().Accent {
		t.Fatal("committed context block must not use Accent background")
	}
	if app.Exists("id:global-search-hint-rooms") {
		t.Fatal("# hint should stay hidden while a Room block is present")
	}
	app.Find("id:global-search-hint-users")
	app.Find("id:global-search-hint-commands")

	// With [Room] in context, typing "/" shows room commands.
	app.Type("id:global-search-input", "/")
	app.Advance(0)
	app.Find("text:Room Details")
	app.Find("text:Leave Room")
	app.Key("backspace")
	app.Advance(0)

	// Type "@" -> "Alice" -> Tab commits [Room] [User].
	app.Type("id:global-search-input", "@")
	app.Advance(0)
	app.Type("id:global-search-input", "Alice")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)
	app.Find("id:global-search-block-user:@alice:example.org")
	if app.Exists("id:global-search-hint-users") {
		t.Fatal("@ hint should hide while a User block is present")
	}

	// Typing "/" with [Room] [User] applies to nearest target (User) + room moderation!
	app.Type("id:global-search-input", "/")
	app.Advance(0)
	app.Find("text:User Details")
	app.Find("text:Kick from Room")
	app.Find("text:Ban from Room")

	// Backspace clears "/", then two Backspaces delete the rightmost committed block (1st arms, 2nd removes).
	app.Key("backspace")
	app.Advance(0)
	if a.globalSearchMode.Get() != paletteAll {
		t.Fatalf("expected / cleared, mode=%v", a.globalSearchMode.Get())
	}
	app.Key("backspace")
	app.Advance(0)
	armed := app.Find("id:global-search-block-user:@alice:example.org")
	if armed.Style.Background != a.roles().Selection {
		t.Fatalf("first backspace should arm rightmost block with Selection bg, got %v", armed.Style.Background)
	}
	app.Key("backspace")
	app.Advance(0)
	if app.Exists("id:global-search-block-user:@alice:example.org") {
		t.Fatal("second backspace should remove armed context block")
	}
}

func TestGlobalSearchSpaceAllowsSecondRoomFilter(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "#")
	app.Advance(0)
	app.Type("id:global-search-input", "Engineering")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)

	// Space block committed -> # Rooms hint MUST remain available so user can pick a room inside the Space!
	app.Find("id:global-search-block-space:!space:example.org")
	app.Find("id:global-search-hint-rooms")

	app.Type("id:global-search-input", "#")
	app.Advance(0)
	// Only rooms inside Engineering (!pub:example.org "General") appear, not Secret Ops.
	app.Find("id:global-search >> text:General")
	if app.Exists("id:global-search >> text:Secret Ops") {
		t.Fatal("room outside selected Space should not appear")
	}
	app.Key("tab")
	app.Advance(0)
	app.Find("id:global-search-block-room:!pub:example.org")
}

func TestGlobalSearchUserFirstShowsSharedRooms(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "@")
	app.Advance(0)
	app.Type("id:global-search-input", "Carol")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)

	app.Find("id:global-search-block-user:@carol:example.org")
	// Carol is only in Secret Ops, not General.
	app.Find("id:global-search >> text:Secret Ops")
	if app.Exists("id:global-search >> text:General") {
		t.Fatal("rooms without Carol should not appear under [Carol]")
	}
}

func TestGlobalSearchAutoServerVsLocalMessageSearch(t *testing.T) {
	pubRoom := paletteBlock{kind: paletteBlockRoom, roomID: "!pub:ex", isPublic: true}
	privRoom := paletteBlock{kind: paletteBlockRoom, roomID: "!priv:ex", isPublic: false}
	space := paletteBlock{kind: paletteBlockSpace, roomID: "!sp:ex"}
	user := paletteBlock{kind: paletteBlockUser, userID: "@alice:ex"}

	if !useServerMessageSearch([]paletteBlock{pubRoom}, "hello") {
		t.Fatal("public room with query text should use server search")
	}
	if !useServerMessageSearch([]paletteBlock{pubRoom, user}, "hello") {
		t.Fatal("public room + user with query text should use server search")
	}
	if useServerMessageSearch([]paletteBlock{pubRoom}, "") {
		t.Fatal("empty query text should use local search")
	}
	if useServerMessageSearch([]paletteBlock{privRoom}, "hello") {
		t.Fatal("private/encrypted room must use local search")
	}
	if useServerMessageSearch([]paletteBlock{space}, "hello") {
		t.Fatal("space scope without single public room must use local search")
	}
	if useServerMessageSearch([]paletteBlock{user}, "hello") {
		t.Fatal("user-only scope must use local search")
	}
}

func TestGlobalSearchPublicRoomsTipAndSettingsServers(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearchIn(paletteRooms)
	app.Advance(0)
	app.Press("text:Search public rooms…")
	app.Advance(0)

	if a.globalSearchMode.Get() != palettePublicRooms {
		t.Fatalf("mode = %v, want palettePublicRooms", a.globalSearchMode.Get())
	}
	if !app.Find("id:global-search-input").Focused {
		t.Fatal("expected input focused after selecting keepOpen action")
	}
	app.Find("id:global-search-public-tip")
	app.Press("id:global-search-manage-servers")
	app.Advance(0)

	if a.globalSearchOpen.Get() {
		t.Fatal("clicking Settings tip should close global search")
	}
	if !a.settingsOpen.Get() || a.settingsTab.Get() != "general" {
		t.Fatalf("expected Settings -> General open, open=%v tab=%q", a.settingsOpen.Get(), a.settingsTab.Get())
	}

	// Add a valid server, then reject an unsafe/invalid server name.
	app.Type("id:settings-search-server-input >> role:textbox", "matrix.org")
	app.Key("enter")
	app.Advance(0)
	if got := a.accountPrefs().Get().DirectoryServers; !slices.Equal(got, []string{"matrix.org"}) {
		t.Fatalf("DirectoryServers = %v, want [matrix.org]", got)
	}
	app.Type("id:settings-search-server-input >> role:textbox", "https://evil.com/path")
	app.Key("enter")
	app.Advance(0)
	if got := a.accountPrefs().Get().DirectoryServers; !slices.Equal(got, []string{"matrix.org"}) {
		t.Fatalf("invalid server should be rejected, got %v", got)
	}
}

func TestGlobalSearchModFPreFillsCurrentRoomBlock(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	app.Key("mod+f")
	app.Advance(0)
	if !a.globalSearchOpen.Get() {
		t.Fatal("mod+f did not open global search")
	}
	app.Find("id:global-search-block-room:!pub:example.org")
	app.Key("mod+f")
	app.Advance(0)
	if a.globalSearchOpen.Get() {
		t.Fatal("second mod+f should toggle global search closed")
	}
}

func TestGlobalSearchDirectRoomShowsRoomWithName(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	// Open-ended search matches the DM room "Bob" and local user Bob; the room
	// row must read "Room with Bob" so it is not confused with the user row.
	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "Bob")
	app.Advance(0)
	app.Find("id:global-search >> text:Room with Bob")
	// A 3-member DM keeps its regular room name (not "Room with ...").
	app.Find("id:global-search >> text:Bob & Carol")

	// Committing the DM room block also displays "Room with Bob".
	app.Key("escape")
	app.Advance(0)
	app.Type("id:global-search-input", "#")
	app.Advance(0)
	app.Type("id:global-search-input", "Bob")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)
	app.Find("id:global-search-block-room:!dm:example.org >> text:Room with Bob")
}

func TestPaletteDirectoryFailureDropsOnlyPreviousQuery(t *testing.T) {
	a, app, store := newRedesignedSearchTestApp(t)
	query := core.NewSignal(a.rootCx, "alice")
	plan := func() searchPlan { return paletteInput{mode: palettePublicRooms, text: query.Get()}.plan() }
	directory := a.newDirectorySearch(a.rootCx, plan)
	app.Settle()
	selectable := func() []string {
		page := directory.page.Get()
		rows := plan().rows(paletteInput{
			public: page.Rooms, publicNext: page.NextBatch != "",
			directory: paletteStatus{loading: directory.loading.Get(), err: directory.errText.Get()},
		})
		var ids []string
		for _, row := range rows {
			if item := a.paletteItem(a.rootCx, row); !item.Disabled {
				ids = append(ids, item.ID)
			}
		}
		return ids
	}

	// Seed Alice's first page, then use a client-less service to fail both requests.
	directory.page.Set(matrix.DirectoryPage{Rooms: []matrix.DirectoryRoom{{RoomID: "!alice:example.org"}}, NextBatch: "more"})
	if got := selectable(); !slices.Equal(got, []string{"public:!alice:example.org", "more:public"}) {
		t.Fatalf("first page selections = %v", got)
	}
	a.matrix = matrix.NewLocalService(store)
	directory.more()
	stepUntil(t, app, "directory pagination error", func() bool { return directory.errText.Get() != "" })
	if got := selectable(); !slices.Equal(got, []string{"public:!alice:example.org"}) || directory.page.Get().NextBatch != "more" {
		t.Fatalf("pagination error: selections = %v, cursor = %q", got, directory.page.Get().NextBatch)
	}

	query.Set("bob")
	app.Advance(0)
	if !directory.loading.Get() || directory.errText.Get() != "" {
		t.Fatal("new query did not start")
	}
	app.Advance(globalSearchDebounce)
	waitUntil(t, app, "new directory query error", func() bool { return directory.errText.Get() != "" })
	if got := selectable(); len(got) != 0 || directory.page.Get().NextBatch != "" {
		t.Fatalf("failed new query: selections = %v, cursor = %q", got, directory.page.Get().NextBatch)
	}
}

func TestPaletteMessageMoreRowLoadingAndEmptyStates(t *testing.T) {
	roomBlock := []paletteBlock{{kind: paletteBlockRoom, roomID: "!r:ex"}}
	// While loading next page, keep Show more row (with loading status) and do
	// not append a duplicate loading status row.
	rows := paletteRows(paletteInput{
		mode:     paletteAll,
		blocks:   roomBlock,
		text:     "hi",
		hits:     []state.SearchHit{{EventID: "$1", RoomID: "!r:ex", Body: "hi"}},
		hitsNext: true,
		messages: paletteStatus{loading: true},
	})
	last := rows[len(rows)-1]
	if last.kind != paletteMoreRow || last.section != paletteSectionMessages || !last.status.loading {
		t.Fatalf("last row = %+v, want loading paletteMoreRow", last)
	}
	for _, r := range rows[:len(rows)-1] {
		if r.kind == paletteStatusRow {
			t.Fatalf("unexpected status row while loading more: %+v", r)
		}
	}

	// Empty hits with a next page must not show "No matching messages" yet.
	rows = paletteRows(paletteInput{
		mode:     paletteAll,
		blocks:   roomBlock,
		text:     "hi",
		hitsNext: true,
		messages: paletteStatus{loading: true},
	})
	if len(rows) != 1 || rows[0].kind != paletteMoreRow {
		t.Fatalf("rows = %+v, want only loading more row", rows)
	}

	// Finished with no hits and no next page shows the empty status.
	rows = paletteRows(paletteInput{
		mode:     paletteAll,
		blocks:   roomBlock,
		text:     "hi",
		messages: paletteStatus{},
	})
	if len(rows) != 1 || rows[0].kind != paletteStatusRow {
		t.Fatalf("rows = %+v, want empty status row", rows)
	}
}

func TestPaletteMessagePartialMatchesSection(t *testing.T) {
	rows := paletteRows(paletteInput{
		mode:   paletteAll,
		blocks: []paletteBlock{{kind: paletteBlockRoom, roomID: "!r:ex"}},
		text:   "friday dinner",
		hits: []state.SearchHit{
			{EventID: "$1", RoomID: "!r:ex", Body: "dinner on friday"},
			{EventID: "$2", RoomID: "!r:ex", Body: "friday", Partial: true},
		},
		hitsNext: true,
	})
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s@%s", r.id(), sectionKey(r.section)))
	}
	// The next page continues the partial matches, under their heading.
	want := []string{"hit:$1@messages", "hit:$2@partial", "more:partial@partial"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}

	// An error while loading more partial matches stays under their heading.
	errRows := paletteRows(paletteInput{
		mode:   paletteAll,
		blocks: []paletteBlock{{kind: paletteBlockRoom, roomID: "!r:ex"}},
		text:   "friday dinner",
		hits: []state.SearchHit{
			{EventID: "$1", RoomID: "!r:ex", Body: "dinner on friday"},
			{EventID: "$2", RoomID: "!r:ex", Body: "friday", Partial: true},
		},
		messages: paletteStatus{err: "boom"},
	})
	last := errRows[len(errRows)-1]
	if last.kind != paletteStatusRow || last.section != paletteSectionPartial {
		t.Fatalf("last error row = %+v, want status in paletteSectionPartial", last)
	}
}

func TestGlobalSearchFindsSelfInUsers(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "@")
	app.Advance(0)
	app.Type("id:global-search-input", "Me")
	app.Advance(0)
	app.Find("id:global-search >> text:@me:example.org")
}

func TestGlobalSearchBlankOpenEndedDoesNotSearchMessages(t *testing.T) {
	rows := paletteRows(paletteInput{
		mode:  paletteAll,
		text:  "hello",
		rooms: []state.Room{{ID: "!r:ex", Name: "Hello Room"}},
		hits:  []state.SearchHit{{EventID: "$m1", RoomID: "!r:ex", Body: "hello world"}},
		local: []matrix.DirectoryUser{{UserID: "@hello:ex", DisplayName: "Hello"}},
	})
	for _, r := range rows {
		if r.kind == paletteHitRow || r.section == paletteSectionMessages {
			t.Fatalf("blank open-ended search must not include message rows, got %+v", r)
		}
	}
}

func TestGlobalSearchPublicRoomSourceSettingAndOverride(t *testing.T) {
	a, app, st := newRedesignedSearchTestApp(t)
	st.WithLock(func(s *state.Store) {
		s.Rooms["!pub2:example.org"] = &state.Room{
			ID: "!pub2:example.org", Name: "Random", IsEncrypted: false,
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)

	// Private room does not show the public-room search source dropdown.
	a.openRoomMessageSearch("!priv:example.org")
	app.Advance(0)
	if app.Exists("id:global-search-source") {
		t.Fatal("encrypted room must not show public-room search source dropdown")
	}

	// DM does not show the public-room search source dropdown.
	a.openRoomMessageSearch("!dm:example.org")
	app.Advance(0)
	if app.Exists("id:global-search-source") {
		t.Fatal("DM room must not show public-room search source dropdown")
	}

	// Public room shows "Search from [Server]" by default.
	a.openRoomMessageSearch("!pub:example.org")
	app.Advance(0)
	app.Find("id:global-search-source >> text:Search from")
	app.Find("id:global-search-source-select >> text:Server")
	if !a.publicRoomSearchOnServer("!pub:example.org") {
		t.Fatal("public room should default to server search")
	}

	// Override !pub:example.org to Local via the footer dropdown.
	app.Press("id:global-search-source-select")
	app.Advance(0)
	app.Press("label:Local")
	app.Advance(0)
	app.Find("id:global-search-source-select >> text:Local")
	if a.publicRoomSearchOnServer("!pub:example.org") {
		t.Fatal("overridden public room should use local search")
	}
	if got := a.accountPrefs().PublicRoomSearchOverride("!pub:example.org"); got != config.RoomSearchLocal {
		t.Fatalf("saved override = %q, want %q", got, config.RoomSearchLocal)
	}
	// Another public room still follows the global Server default.
	if !a.publicRoomSearchOnServer("!pub2:example.org") {
		t.Fatal("other public room should still follow global server default")
	}

	// Switch the global General setting to Local.
	a.globalSearchOpen.Set(false)
	a.openSettingsTab("general")
	app.Advance(0)
	app.Press("id:settings-public-room-search >> text:Local")
	app.Advance(0)
	if got := a.prefsStore.Get().PublicRoomSearch; got != config.PublicRoomSearchLocal {
		t.Fatalf("prefs PublicRoomSearch = %q, want %q", got, config.PublicRoomSearchLocal)
	}
	if a.publicRoomSearchOnServer("!pub2:example.org") {
		t.Fatal("unoverridden public room should now follow global local default")
	}

	// Override !pub2:example.org to Server while global default is Local.
	a.settingsOpen.Set(false)
	a.openRoomMessageSearch("!pub2:example.org")
	app.Advance(0)
	app.Find("id:global-search-source-select >> text:Local")
	app.Press("id:global-search-source-select")
	app.Advance(0)
	app.Press("label:Server")
	app.Advance(0)
	app.Find("id:global-search-source-select >> text:Server")
	if !a.publicRoomSearchOnServer("!pub2:example.org") {
		t.Fatal("overridden public room should use server search")
	}
	if got := a.accountPrefs().PublicRoomSearchOverride("!pub2:example.org"); got != config.RoomSearchServer {
		t.Fatalf("saved override for !pub2 = %q, want %q", got, config.RoomSearchServer)
	}
	// Switching !pub2 back to Local (matching the global default) clears its override.
	app.Press("id:global-search-source-select")
	app.Advance(0)
	app.Press("label:Local")
	app.Advance(0)
	if got := a.accountPrefs().PublicRoomSearchOverride("!pub2:example.org"); got != config.RoomSearchDefault {
		t.Fatalf("cleared override for !pub2 = %q, want empty", got)
	}
}

func TestGlobalSearchMessageSortOrder(t *testing.T) {
	a, app, _ := newRedesignedSearchTestApp(t)

	// A room's messages without words have no order to choose.
	a.openRoomMessageSearch("!priv:example.org")
	app.Advance(0)
	if app.Exists("id:global-search-sort") {
		t.Fatal("message search without words must not show the sort dropdown")
	}

	app.Type("id:global-search-input", "deploy")
	app.Advance(0)
	app.Find("id:global-search-sort >> text:Sort")
	app.Find("id:global-search-sort-select >> text:Newest")
	app.Press("id:global-search-sort-select")
	app.Advance(0)
	app.Press("label:Most relevant")
	app.Advance(0)
	app.Find("id:global-search-sort-select >> text:Most relevant")
	app.Key("x")
	if got := app.Find("id:global-search-input").Text; got != "deployx" {
		t.Fatalf("query after sorting and typing = %q", got)
	}

	// Opened again, the palette lists the newest messages first.
	a.globalSearchOpen.Set(false)
	app.Advance(0)
	a.openRoomMessageSearch("!priv:example.org")
	a.globalSearchQuery.Set("deploy")
	app.Advance(0)
	app.Find("id:global-search-sort-select >> text:Newest")

	// In a public room, Sort and Search from sit together inside the footer
	// without overflowing even at a narrow phone width.
	a.openRoomMessageSearch("!pub:example.org")
	a.globalSearchQuery.Set("deploy")
	app.Advance(0)
	app.Press("id:global-search-sort-select")
	app.Advance(0)
	app.Press("label:Most relevant")
	app.Advance(0)
	for _, w := range []core.Points{1280, 360, 320} {
		app.Resize(w, 800)
		app.Advance(0)
		f := app.Find("id:global-search-footer").Bounds()
		sortB := app.Find("id:global-search-sort").Bounds()
		srcB := app.Find("id:global-search-source").Bounds()
		maxX := f.Origin.X + f.Size.Width - uiPt(14) + 1
		if sortB.Origin.X+sortB.Size.Width > maxX || srcB.Origin.X+srcB.Size.Width > maxX {
			t.Errorf("w=%.0f footer overflow: footer=%+v sort=%+v source=%+v", w, f, sortB, srcB)
		}
		if w == 1280 && sortB.Origin.Y != srcB.Origin.Y {
			t.Errorf("desktop footer wrapped unexpectedly: sort=%+v source=%+v", sortB, srcB)
		}
	}
}

func TestPalettePeopleListsThreePIDMatchFirst(t *testing.T) {
	act := paletteAction{id: "threepid-terms", label: "Accept"}
	rows := paletteRows(paletteInput{
		mode:  palettePeople,
		text:  "alice@example.org",
		local: []matrix.DirectoryUser{{UserID: "@alice:example.org", DisplayName: "Alice"}},
		found: []matrix.DirectoryUser{{UserID: "@bob:example.org"}},
		threePID: paletteThreePIDRows{
			user:    &matrix.DirectoryUser{UserID: "@alice:example.org", DisplayName: "Alice"},
			address: "alice@example.org",
			action:  &act,
		},
	})
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.id())
	}
	want := []string{"user:@alice:example.org", "user:@bob:example.org", "action:threepid-terms"}
	if !slices.Equal(ids, want) {
		t.Fatalf("rows = %v, want %v", ids, want)
	}
	if rows[0].address != "alice@example.org" {
		t.Fatalf("first row address = %q, want the address it was found by", rows[0].address)
	}
	if rows[2].section != paletteSectionFind {
		t.Fatalf("action section = %v, want find", rows[2].section)
	}
}

func TestPalettePeopleThreePIDStatusJoinsPeopleStatus(t *testing.T) {
	statusOf := func(in paletteInput) *paletteRow {
		for _, r := range paletteRows(in) {
			if r.kind == paletteStatusRow {
				return &r
			}
		}
		return nil
	}
	loading := statusOf(paletteInput{mode: palettePeople, text: "+81 90 1234 5678",
		threePID: paletteThreePIDRows{address: "+819012345678", status: paletteStatus{loading: true}}})
	if loading == nil || !loading.status.loading {
		t.Fatalf("status = %+v, want loading while the lookup runs", loading)
	}
	failed := statusOf(paletteInput{mode: palettePeople, text: "bob@example.org",
		threePID: paletteThreePIDRows{address: "bob@example.org", status: paletteStatus{err: "boom"}}})
	if failed == nil || failed.status.err != "boom" {
		t.Fatalf("status = %+v, want the lookup error when no one is found", failed)
	}
	if found := statusOf(paletteInput{mode: palettePeople, text: "bob@example.org",
		found:    []matrix.DirectoryUser{{UserID: "@bob:example.org"}},
		threePID: paletteThreePIDRows{address: "bob@example.org", status: paletteStatus{err: "boom"}}}); found != nil {
		t.Fatalf("status = %+v, want none when the directory found someone", found)
	}
}
