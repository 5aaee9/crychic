// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func paletteRowIDs(rows []paletteRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.id())
	}
	return out
}

func TestSplitPalettePrefix(t *testing.T) {
	for q, want := range map[string]struct {
		mode paletteMode
		text string
	}{
		"":             {paletteAll, ""},
		" lobby ":      {paletteAll, " lobby "},
		"# lobby":      {paletteRooms, "lobby"},
		"#lobby:x.org": {paletteRooms, "lobby:x.org"},
		"@ bob":        {palettePeople, "bob"},
		">theme":       {paletteCommands, "theme"},
		"? hello":      {paletteMessages, "hello"},
	} {
		mode, text := splitPalettePrefix(q)
		if mode != want.mode || text != want.text {
			t.Errorf("splitPalettePrefix(%q) = %v, %q, want %v, %q", q, mode, text, want.mode, want.text)
		}
	}
}

func TestParsePaletteTarget(t *testing.T) {
	for q, want := range map[string]string{
		"#room:x.org": "target:#room:x.org",
		"!abc:x.org":  "target:!abc:x.org",
		"@bob:x.org":  "user:@bob:x.org",
		"https://matrix.to/#/%23room:x.org?via=y.org":  "target:#room:x.org",
		"https://matrix.to/#/@bob:x.org":               "user:@bob:x.org",
		"matrix:r/room:x.org":                          "target:#room:x.org",
		"https://matrix.to/#/!abc:x.org/$ev?via=x.org": "target:!abc:x.org",
	} {
		mode, body := splitPalettePrefix(q)
		got, ok := mode.target(body)
		if !ok || got.key() != want {
			t.Errorf("target(%q) = %+v, %v, want %s", q, got, ok, want)
		}
	}
	if t2, _ := parsePaletteTarget("https://matrix.to/#/%23room:x.org?via=y.org"); !slices.Equal(t2.via, []string{"y.org"}) {
		t.Errorf("via = %v", t2.via)
	}
	if t2, _ := parsePaletteTarget("https://matrix.to/#/!abc:x.org/$ev?via=x.org"); t2.event != "$ev" {
		t.Errorf("event = %q", t2.event)
	}
	for _, q := range []string{"lobby", "#room", "@bob", "bob:x.org"} {
		if got, ok := parsePaletteTarget(q); ok {
			t.Errorf("parsePaletteTarget(%q) = %+v, want none", q, got)
		}
	}
}

func TestPaletteRowsAll(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	rooms := []state.Room{
		{ID: "!lobby:x.org", Name: "Lobby", SortingTimestamp: t0},
		{ID: "!lounge:x.org", Name: "Lounge", SortingTimestamp: t0.Add(time.Hour)},
		{ID: "!space:x.org", Name: "Lab Space", IsSpace: true, SortingTimestamp: t0.Add(2 * time.Hour)},
	}
	got := paletteRowIDs(paletteRows(paletteInput{rooms: rooms}))
	if want := []string{"room:!lounge:x.org", "room:!lobby:x.org"}; !slices.Equal(got, want) {
		t.Fatalf("empty query = %v, want the recent rooms %v", got, want)
	}

	alice := matrix.DirectoryUser{UserID: "@alice:x.org", DisplayName: "Alice"}
	in := paletteInput{
		text:     "l",
		rooms:    rooms,
		local:    []matrix.DirectoryUser{alice},
		commands: []paletteAction{{id: "c"}},
		settings: []paletteAction{{id: "s"}},
		find:     []paletteAction{{id: "f"}},
	}
	got = paletteRowIDs(paletteRows(in))
	want := []string{"room:!lounge:x.org", "room:!lobby:x.org", "room:!space:x.org", "user:@alice:x.org", "action:c", "action:s", "action:f"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestPaletteRowsTarget(t *testing.T) {
	rooms := []state.Room{{ID: "!a:x.org", CanonicalAlias: "#a:x.org"}}
	target := func(q string) *paletteTarget {
		t, _ := parsePaletteTarget(q)
		return &t
	}
	if got := paletteRowIDs(paletteRows(paletteInput{mode: paletteRooms, text: "a:x.org", target: target("#A:x.org"), rooms: rooms})); got[0] != "room:!a:x.org" {
		t.Fatalf("a joined room's address must open the room: %v", got)
	}
	in := paletteInput{mode: paletteRooms, text: "b:x.org", target: target("#b:x.org"), rooms: rooms}
	if got := paletteRowIDs(paletteRows(in)); got[0] != "target:#b:x.org" {
		t.Fatalf("an unknown address must be previewed: %v", got)
	}
	in.preview = &state.SpaceChildRoom{ID: "!a:x.org"}
	if got := paletteRowIDs(paletteRows(in)); got[0] != "room:!a:x.org" {
		t.Fatalf("an alias of a joined room must open it once its summary names it: %v", got)
	}
	bob := matrix.DirectoryUser{UserID: "@bob:x.org", DisplayName: "Bob"}
	rows := paletteRows(paletteInput{mode: palettePeople, text: "bob:x.org", target: target("@bob:x.org"), targetUser: &bob, found: []matrix.DirectoryUser{bob}})
	if got := paletteRowIDs(rows); !slices.Equal(got, []string{"user:@bob:x.org"}) || rows[0].user.DisplayName != "Bob" {
		t.Fatalf("typed user rows = %v", got)
	}
}

func TestPaletteRowsDirectory(t *testing.T) {
	joined := []state.Room{{ID: "!a:x.org", Name: "Alpha"}}
	public := []matrix.DirectoryRoom{{RoomID: "!a:x.org", Joined: true}, {RoomID: "!b:x.org"}}

	got := paletteRowIDs(paletteRows(paletteInput{mode: paletteRooms, text: "alpha", rooms: joined, public: public, publicNext: true}))
	want := []string{"room:!a:x.org", "public:!b:x.org", "more:public"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	got = paletteRowIDs(paletteRows(paletteInput{mode: paletteRooms, rooms: joined, public: public, publicNext: true, directory: paletteStatus{loading: true}}))
	want = []string{"public:!a:x.org", "public:!b:x.org", "status:public"}
	if !slices.Equal(got, want) {
		t.Fatalf("loading rows = %v, want %v", got, want)
	}
	got = paletteRowIDs(paletteRows(paletteInput{mode: paletteRooms, text: "alpha", rooms: joined, public: public[:1]}))
	want = []string{"room:!a:x.org", "status:public"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows without other public rooms = %v, want %v", got, want)
	}
}

func TestPaletteRowsPeopleAndMessages(t *testing.T) {
	alice := matrix.DirectoryUser{UserID: "@alice:x.org", DisplayName: "Alice"}
	got := paletteRowIDs(paletteRows(paletteInput{mode: palettePeople, text: "ali", local: []matrix.DirectoryUser{alice}, found: []matrix.DirectoryUser{alice}}))
	if want := []string{"user:@alice:x.org"}; !slices.Equal(got, want) {
		t.Fatalf("people = %v, want %v", got, want)
	}
	if got := paletteRowIDs(paletteRows(paletteInput{mode: palettePeople, text: "nobody"})); !slices.Equal(got, []string{"status:people"}) {
		t.Fatalf("no match rows = %v", got)
	}
	if got := paletteRows(paletteInput{mode: palettePeople}); len(got) != 0 {
		t.Fatalf("empty query rows = %v", paletteRowIDs(got))
	}

	hits := []state.SearchHit{{EventID: "$1"}}
	rows := paletteRows(paletteInput{mode: paletteMessages, hits: hits, hitsNext: true})
	if got := paletteRowIDs(rows); !slices.Equal(got, []string{"hit:$1", "more:messages"}) || rows[0].section != paletteSectionMentions {
		t.Fatalf("mention rows = %v", got)
	}
	rows = paletteRows(paletteInput{mode: paletteMessages, text: "hi"})
	if got := paletteRowIDs(rows); !slices.Equal(got, []string{"status:messages"}) || rows[0].section != paletteSectionMessages {
		t.Fatalf("no hit rows = %v", got)
	}
}

func TestNetworkMenuEntries(t *testing.T) {
	got := networkMenuEntries([]matrix.DirectoryNetwork{
		{Protocol: "gitter", InstanceID: "g"},
		{Protocol: "irc", InstanceID: "libera"},
		{Protocol: "irc", InstanceID: "oftc"},
	})
	var keys []string
	for _, e := range got {
		keys = append(keys, e.key())
	}
	want := []string{"heading:gitter", "network:g", "heading:irc", "network:libera", "network:oftc"}
	if !slices.Equal(keys, want) {
		t.Fatalf("entries = %v, want %v", keys, want)
	}
}

func TestServerNameList(t *testing.T) {
	if got := normalizeServerName(" https://Matrix.org/ "); got != "Matrix.org" {
		t.Errorf("normalized = %q", got)
	}
	list := addServerName(nil, "a.org")
	list = addServerName(list, "b.org")
	list = addServerName(list, "A.org")
	if !slices.Equal(list, []string{"a.org", "b.org"}) {
		t.Fatalf("added = %v", list)
	}
	if got := removeServerName(list, "A.ORG"); !slices.Equal(got, []string{"b.org"}) || len(list) != 2 {
		t.Fatalf("removed = %v, original = %v", got, list)
	}
}

func TestRoomAddress(t *testing.T) {
	for q, want := range map[string]string{
		" #room:x.org ": "#room:x.org",
		"!abc:x.org":    "!abc:x.org",
		"!abc":          "!abc",
		"#room":         "",
		"!":             "",
		"#a b:x.org":    "",
		"room":          "",
	} {
		if got := roomAddress(q); got != want {
			t.Errorf("roomAddress(%q) = %q, want %q", q, got, want)
		}
	}
}

func TestLocalPeopleMatching(t *testing.T) {
	st := state.NewStore()
	st.Account.UserID = "@me:x.org"
	st.Members["!a:x.org"] = []state.Member{
		{UserID: "@me:x.org", DisplayName: "Ali Me"},
		{UserID: "@zed:x.org", DisplayName: "Zed Ali"},
		{UserID: "@alice:x.org", DisplayName: "Alice"},
	}
	st.Members["!b:x.org"] = []state.Member{{UserID: "@alice:x.org", DisplayName: "Alice"}, {UserID: "@carol:x.org"}}

	got := localPeopleMatching(st, " ali ", 10)
	want := []id.UserID{"@alice:x.org", "@zed:x.org"}
	var ids []id.UserID
	for _, u := range got {
		ids = append(ids, u.UserID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("matches = %v, want %v", ids, want)
	}
	if got := localPeopleMatching(st, "ali", 1); len(got) != 1 {
		t.Fatalf("limit not applied: %v", got)
	}
}

// A disambiguated member is listed under their own name, since the row shows
// their user ID beneath it.
func TestLocalPeopleMatchingDropsAddedUserID(t *testing.T) {
	st := state.NewStore()
	st.Members["!a:x.org"] = []state.Member{
		{UserID: "@alice:x.org", DisplayName: "Alice (@alice:x.org)"},
		{UserID: "@mallory:x.org", DisplayName: "Alice (@mallory:x.org)"},
	}
	got := localPeopleMatching(st, "alice", 10)
	if len(got) != 2 {
		t.Fatalf("matches = %v", got)
	}
	for _, u := range got {
		if u.DisplayName != "Alice" {
			t.Errorf("%s listed as %q, want Alice", u.UserID, u.DisplayName)
		}
	}
}

func TestGlobalSearchPalette(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here", SortingTimestamp: t0}
		s.Rooms["!there:example.org"] = &state.Room{ID: "!there:example.org", Name: "There", SortingTimestamp: t0.Add(time.Hour)}
		s.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", Name: "Thermal Space", IsSpace: true}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	app.Key("mod+k")
	app.Advance(0)
	requireTexts(t, app, "Recent", "All", "Rooms", "People", "Commands", "Messages")
	for prefix, want := range map[string]paletteMode{"?": paletteMessages, "#": paletteRooms, "@": palettePeople, ">": paletteCommands} {
		app.KeyPress("id:global-search-input", prefix)
		app.Advance(0)
		if a.globalSearchMode.Get() != want || a.globalSearchQuery.Get() != "" {
			t.Fatalf("prefix %q: mode=%v query=%q", prefix, a.globalSearchMode.Get(), a.globalSearchQuery.Get())
		}
		if got := app.Find("id:global-search-input").Text; got != "" {
			t.Fatalf("visible prefix %q", got)
		}
		app.KeyPress("id:global-search-input", "Backspace")
		app.Advance(0)
		if a.globalSearchMode.Get() != paletteAll {
			t.Fatal("empty Backspace did not reset mode")
		}
	}

	app.Compose("id:global-search-input", "?")
	app.KeyPress("id:global-search-input", "Backspace")
	app.Commit("id:global-search-input", "? 你好")
	app.Advance(0)
	if got := app.Find("id:global-search-input").Text; got != "你好" || a.globalSearchMode.Get() != paletteMessages {
		t.Fatalf("IME commit: %q mode=%v", got, a.globalSearchMode.Get())
	}
	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "ther")
	app.Advance(0)
	requireTexts(t, app, "There", "Thermal Space", "Spaces", "Find “ther” in public rooms")

	// The first match is lit, and Enter opens it.
	app.Key("enter")
	app.Advance(0)
	if a.globalSearchOpen.Get() {
		t.Fatal("opening a room must close the palette")
	}
	if got := a.selectedRoom.Get(); got != "!there:example.org" {
		t.Fatalf("selected room = %q, want There", got)
	}

	// Commands run from the palette and close it.
	app.Key("mod+k")
	app.Advance(0)
	app.Type("id:global-search-input", "> new sp")
	app.Advance(0)
	requireTexts(t, app, "New Space")
	app.Key("enter")
	app.Advance(0)
	if a.globalSearchOpen.Get() || !a.createRoomOpen.Get() || !a.createRoomTarget.Get().Space {
		t.Fatal("the New Space command must close the palette and open the create dialog for a space")
	}
	a.createRoomOpen.Set(false)
	app.Advance(0)

	// Changing mode keeps the text.
	a.openGlobalSearch()
	app.Advance(0)
	app.Type("id:global-search-input", "bob")
	app.Advance(0)
	app.Press("role:radio >> text:People")
	app.Advance(0)
	if got := a.globalSearchQuery.Get(); got != "bob" || a.globalSearchMode.Get() != palettePeople {
		t.Fatalf("query = %q, want bob in People", got)
	}
	app.Key("escape")
	app.Advance(0)
	app.Key("escape")
	app.Advance(0)
	if a.globalSearchOpen.Get() {
		t.Fatal("Escape on an empty query must close the palette")
	}
}

func TestGlobalSearchShortcutsToggle(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	// mod+k and mod+p open in all-mode and toggle closed while cleaning query state.
	for _, key := range []string{"mod+k", "mod+p"} {
		app.Key(key)
		app.Advance(0)
		if !a.globalSearchOpen.Get() || a.globalSearchQuery.Get() != "" {
			t.Fatalf("%s open: open=%v query=%q, want open with empty query", key, a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
		}
		app.Type("id:global-search-input", "here")
		app.Advance(0)
		app.Key(key)
		app.Advance(0)
		if a.globalSearchOpen.Get() || a.globalSearchQuery.Get() != "" {
			t.Fatalf("%s close: open=%v query=%q, want closed with reset query", key, a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
		}
	}

	// mod+shift+p opens directly in commands mode and toggles closed.
	app.Key("mod+shift+p")
	app.Advance(0)
	if !a.globalSearchOpen.Get() || a.globalSearchMode.Get() != paletteCommands || a.globalSearchQuery.Get() != "" {
		t.Fatalf("mod+shift+p open: open=%v query=%q, want empty Commands", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}
	requireTexts(t, app, "New Room", "New Space")
	app.Key("mod+shift+p")
	app.Advance(0)
	if a.globalSearchOpen.Get() || a.globalSearchQuery.Get() != "" {
		t.Fatalf("mod+shift+p close: open=%v query=%q, want closed with reset query", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}

	// mod+shift+p while open in all-mode switches to commands mode keeping the text,
	// then pressing mod+shift+p again closes it.
	app.Key("mod+p")
	app.Advance(0)
	app.Type("id:global-search-input", "new sp")
	app.Advance(0)
	app.Key("mod+shift+p")
	app.Advance(0)
	if !a.globalSearchOpen.Get() || a.globalSearchMode.Get() != paletteCommands || a.globalSearchQuery.Get() != "new sp" {
		t.Fatalf("mod+shift+p switch: open=%v query=%q, want new sp in Commands", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}
	requireTexts(t, app, "New Space")
	app.Key("mod+shift+p")
	app.Advance(0)
	if a.globalSearchOpen.Get() {
		t.Fatal("second mod+shift+p must close the palette")
	}

	// Palette shortcuts must not open while another modal covers the window.
	a.settingsOpen.Set(true)
	app.Advance(0)
	for _, key := range []string{"mod+k", "mod+p", "mod+shift+p"} {
		app.Key(key)
		app.Advance(0)
		if a.globalSearchOpen.Get() {
			t.Fatalf("%s opened palette while settings modal was open", key)
		}
	}
}

func TestMatchPaletteActions(t *testing.T) {
	acts := []paletteAction{
		{id: "theme", label: "切换浅色/深色外观", keywords: []string{"Switch Appearance"}},
		{id: "room", label: "新建房间", keywords: []string{"New Room"}},
		{id: "space", label: "新建空间", keywords: []string{"New Space"}},
	}
	ids := func(acts []paletteAction) []string {
		var out []string
		for _, a := range acts {
			out = append(out, a.id)
		}
		return out
	}
	for q, want := range map[string][]string{
		"":           {"theme", "room", "space"},
		"新建":         {"room", "space"},
		"appearance": {"theme"},
		"new sp":     {"space"},
	} {
		if got := ids(matchPaletteActions(acts, q)); !slices.Equal(got, want) {
			t.Errorf("match %q = %v, want %v", q, got, want)
		}
	}
}

func TestParseMessageQuery(t *testing.T) {
	cases := []struct {
		query   string
		filters []messageFilter
		editing *editingMessageFilter
		text    string
	}{
		{
			query: "hello world",
			text:  "hello world",
		},
		{
			query:   "room:#gen:x.org hello",
			filters: []messageFilter{{kind: messageFilterRoom, value: "#gen:x.org"}},
			text:    "hello",
		},
		{
			query:   `ROOM:General SPACE:"Dev Team" deploy`,
			filters: []messageFilter{{kind: messageFilterRoom, value: "General"}, {kind: messageFilterSpace, value: "Dev Team"}},
			text:    "deploy",
		},
		{
			query:   `room:"Say \"Hi\"" ok`,
			filters: []messageFilter{{kind: messageFilterRoom, value: `Say "Hi"`}},
			text:    "ok",
		},
		{
			query: `"room:literal" world`,
			text:  `"room:literal" world`,
		},
		{
			query:   "room:gen",
			editing: &editingMessageFilter{kind: messageFilterRoom, value: "gen", start: 0, end: 8},
		},
		{
			query:   "room:gen ",
			filters: []messageFilter{{kind: messageFilterRoom, value: "gen"}},
		},
		{
			query:   `hello room:"My `,
			editing: &editingMessageFilter{kind: messageFilterRoom, value: "My ", start: 6, end: 15},
			text:    "hello",
		},
		{
			query:   `room:"My Room"`,
			filters: []messageFilter{{kind: messageFilterRoom, value: "My Room"}},
		},
		{
			query:   "space:work bug",
			filters: []messageFilter{{kind: messageFilterSpace, value: "work"}},
			text:    "bug",
		},
	}
	for _, tc := range cases {
		got := parseMessageQuery(tc.query)
		want := parsedMessageQuery{filters: tc.filters, editing: tc.editing, text: tc.text}
		if !got.same(want) {
			t.Errorf("parseMessageQuery(%q) = %+v (editing=%+v), want %+v (editing=%+v)", tc.query, got, got.editing, want, want.editing)
		}
	}
}

func TestResolveMessageScope(t *testing.T) {
	st := state.NewStore()
	st.Rooms["!gen:x.org"] = &state.Room{ID: "!gen:x.org", Name: "General", CanonicalAlias: "#general:x.org"}
	st.Rooms["!gen2:x.org"] = &state.Room{ID: "!gen2:x.org", Name: "General Archive"}
	st.Rooms["!ops:x.org"] = &state.Room{ID: "!ops:x.org", Name: "Ops", DMUserID: "@ops:x.org"}
	st.Rooms["!deep:x.org"] = &state.Room{ID: "!deep:x.org", Name: "Deep"}
	st.Rooms["!work:x.org"] = &state.Room{ID: "!work:x.org", Name: "Work Space", IsSpace: true}
	st.Rooms["!sub:x.org"] = &state.Room{ID: "!sub:x.org", Name: "Sub Space", IsSpace: true}
	st.Rooms["!empty:x.org"] = &state.Room{ID: "!empty:x.org", Name: "Empty Space", IsSpace: true}
	st.SpaceEdges["!work:x.org"] = []id.RoomID{"!gen:x.org", "!sub:x.org"}
	st.SpaceEdges["!sub:x.org"] = []id.RoomID{"!deep:x.org"}
	st.LeftRooms["!old:x.org"] = &state.LeftRoom{Room: state.Room{ID: "!old:x.org", Name: "Old General"}}

	a := &App{store: st}
	refs := []searchScopeRef{{kind: messageFilterSpace, roomID: "!work:x.org"}, {roomID: "!gen:x.org"}}
	combined := a.resolveMessageScope(refs, []messageFilter{{value: "Ops"}})
	if !combined.equal(messageScope{filtered: true, rooms: []id.RoomID{"!deep:x.org", "!gen:x.org", "!ops:x.org"}}) {
		t.Fatalf("combined space, room and typed filter: %+v", combined)
	}
	cases := []struct {
		name    string
		filters []messageFilter
		want    messageScope
	}{
		{
			name: "unfiltered",
			want: messageScope{},
		},
		{
			name:    "exact name wins over substring",
			filters: []messageFilter{{kind: messageFilterRoom, value: "General"}},
			want:    messageScope{filtered: true, rooms: []id.RoomID{"!gen:x.org"}},
		},
		{
			name:    "partial name unions joined and left rooms",
			filters: []messageFilter{{kind: messageFilterRoom, value: "gen"}},
			want:    messageScope{filtered: true, rooms: []id.RoomID{"!gen2:x.org", "!gen:x.org", "!old:x.org"}},
		},
		{
			name:    "alias and dm user",
			filters: []messageFilter{{kind: messageFilterRoom, value: "#general:x.org"}, {kind: messageFilterRoom, value: "@ops:x.org"}},
			want:    messageScope{filtered: true, rooms: []id.RoomID{"!gen:x.org", "!ops:x.org"}},
		},
		{
			name:    "space expands sub-spaces and unions with room",
			filters: []messageFilter{{kind: messageFilterSpace, value: "Work Space"}, {kind: messageFilterRoom, value: "!ops:x.org"}},
			want:    messageScope{filtered: true, rooms: []id.RoomID{"!deep:x.org", "!gen:x.org", "!ops:x.org"}},
		},
		{
			name:    "unmatched filter stays filtered empty",
			filters: []messageFilter{{kind: messageFilterRoom, value: "nowhere"}},
			want:    messageScope{filtered: true},
		},
		{
			name:    "empty space stays filtered empty",
			filters: []messageFilter{{kind: messageFilterSpace, value: "Empty Space"}},
			want:    messageScope{filtered: true},
		},
	}
	for _, tc := range cases {
		got := a.resolveMessageScope(nil, tc.filters)
		if !got.equal(tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestPaletteRowsMessageFilters(t *testing.T) {
	rooms := []state.Room{
		{ID: "!gen:x.org", Name: "General"},
		{ID: "!space:x.org", Name: "Lab Space", IsSpace: true},
	}
	leftRooms := []state.Room{
		{ID: "!old:x.org", Name: "Old General"},
	}
	text := "room:gen"
	rows := paletteRows(paletteInput{
		mode:      paletteAll,
		text:      text,
		msg:       parseMessageQuery("room:gen"),
		rooms:     rooms,
		leftRooms: leftRooms,
	})
	if got, want := paletteRowIDs(rows), []string{"filter:!gen:x.org", "filter:!old:x.org"}; !slices.Equal(got, want) {
		t.Fatalf("all-mode room filter completion = %v, want %v", got, want)
	}
	if !rows[1].left || rows[0].left {
		t.Fatalf("left flags = (%v, %v), want (false, true)", rows[0].left, rows[1].left)
	}

	text = "space:lab"
	rows = paletteRows(paletteInput{
		mode:  paletteMessages,
		text:  text,
		msg:   parseMessageQuery("space:lab"),
		rooms: rooms,
	})
	if got, want := paletteRowIDs(rows), []string{"filter:!space:x.org"}; !slices.Equal(got, want) || rows[0].section != paletteSectionSpaces {
		t.Fatalf("space filter completion = %v, want %v", got, want)
	}

	text = "room:gen"
	rows = paletteRows(paletteInput{
		mode:  paletteAll,
		text:  text,
		msg:   parseMessageQuery("room:gen "),
		rooms: rooms,
	})
	if len(rows) != 1 || rows[0].section != paletteSectionMentions || rows[0].kind != paletteStatusRow {
		t.Fatalf("completed empty-term filter rows = %+v, want mentions status", rows)
	}
}

func TestGlobalSearchFilterAutocomplete(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here", CanonicalAlias: "#here:example.org", SortingTimestamp: t0}
		s.Rooms["!there:example.org"] = &state.Room{ID: "!there:example.org", Name: "There", SortingTimestamp: t0.Add(time.Hour)}
		s.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", Name: "Thermal Space", IsSpace: true}
		s.SpaceEdges["!space:example.org"] = []id.RoomID{"!here:example.org"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	app.Key("mod+k")
	app.Advance(0)
	app.Type("id:global-search-input", "room:he")
	app.Advance(0)
	requireTexts(t, app, "Here", "Local")
	app.Key("enter")
	app.Advance(0)
	if !a.globalSearchOpen.Get() {
		t.Fatal("completing a room filter must keep the palette open")
	}
	if got := a.globalSearchQuery.Get(); got != "" {
		t.Fatalf("query after room completion = %q", got)
	}
	app.Find("label:Remove Here")
	requireTexts(t, app, "Recent Mentions")

	app.Type("id:global-search-input", "space:ther")
	app.Advance(0)
	requireTexts(t, app, "Thermal Space")
	app.Key("enter")
	app.Advance(0)
	if !a.globalSearchOpen.Get() {
		t.Fatal("completing a space filter must keep the palette open")
	}
	if got := a.globalSearchQuery.Get(); got != "" {
		t.Fatalf("query after space completion = %q", got)
	}
	app.Find("label:Remove Thermal Space")
	app.Resize(340, 640)
	app.Advance(0)
	input := app.Find("id:global-search-input").Frame
	pill := app.Find("id:global-search-scopes").Frame
	if input.Size.Width < 96 || input.Origin.X+input.Size.Width > 340 || pill.Size.Width <= 0 {
		t.Fatalf("scope viewport=%+v input=%+v", pill, input)
	}
	app.Resize(1024, 720)
	app.Advance(0)
	app.Press("label:Remove Here")
	app.Advance(0)
	if !a.globalSearchOpen.Get() || len(a.globalSearchScopes.Get()) != 1 {
		t.Fatal("removing one scope should keep the other and the palette")
	}
	app.KeyPress("id:global-search-input", "Backspace")
	app.Advance(0)
	if len(a.globalSearchScopes.Get()) != 0 || a.globalSearchMode.Get() != paletteMessages {
		t.Fatal("Backspace should only remove the last scope")
	}
	app.Type("id:global-search-input", "deploy room:he ")
	app.Advance(0)
	if len(a.globalSearchScopes.Get()) != 0 || a.globalSearchQuery.Get() != "deploy room:he " {
		t.Fatal("ambiguous filter must remain editable")
	}
	app.Clear("id:global-search-input")
	app.Type("id:global-search-input", "deploy room:Here ")
	app.Advance(0)
	if a.globalSearchQuery.Get() != "deploy " {
		t.Fatalf("query=%q", a.globalSearchQuery.Get())
	}
	app.Find("label:Remove Here")
	app.Type("id:global-search-input", `space:"Thermal Space" `)
	app.Advance(0)
	app.Find("label:Remove Thermal Space")
	app.Press("id:global-search-scope-!space:example.org")
	app.Advance(0)
	if a.globalSearchOpen.Get() || a.selectedSpace.Get() != "!space:example.org" {
		t.Fatalf("space press: open=%v space=%v", a.globalSearchOpen.Get(), a.selectedSpace.Get())
	}
}

func TestRoomSearchUsesGlobalSearch(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here", CanonicalAlias: "#here:example.org"}
		s.Rooms["!dup1:example.org"] = &state.Room{ID: "!dup1:example.org", Name: "Shared"}
		s.Rooms["!dup2:example.org"] = &state.Room{ID: "!dup2:example.org", Name: "Shared"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	requireRoomScope := func(want id.RoomID) {
		t.Helper()
		field := app.Find("id:global-search-input")
		refs := a.globalSearchScopes.Get()
		if a.globalSearchMode.Get() != paletteMessages || field.Text != "" || !slices.Equal(refs, []searchScopeRef{{roomID: want}}) {
			t.Fatalf("room search: mode=%v input=%q scopes=%v, want %s", a.globalSearchMode.Get(), field.Text, refs, want)
		}
		app.Find("id:global-search-scope-" + string(want))
	}
	// Mod+F opens global search pre-filtered to the active room and toggles closed.
	app.Key("mod+f")
	app.Advance(0)
	requireRoomScope("!here:example.org")
	app.Key("mod+f")
	app.Advance(0)
	if a.globalSearchOpen.Get() || a.globalSearchQuery.Get() != "" {
		t.Fatalf("mod+f close: open=%v query=%q", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}

	// Mod+F while open in All mode switches to room search (empty) or messages (with text).
	app.Key("mod+k")
	app.Advance(0)
	app.Key("mod+f")
	app.Advance(0)
	requireRoomScope("!here:example.org")
	app.Key("mod+f")
	app.Advance(0)

	app.Key("mod+k")
	app.Advance(0)
	app.Type("id:global-search-input", "deploy")
	app.Advance(0)
	app.Key("mod+f")
	app.Advance(0)
	if !a.globalSearchOpen.Get() || a.globalSearchMode.Get() != paletteMessages || a.globalSearchQuery.Get() != "deploy" {
		t.Fatalf("mod+f with text: open=%v query=%q", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}
	app.Key("mod+f")
	app.Advance(0)

	// Duplicate room names keep an exact scope when triggered from header button.
	a.selectRoom("!dup1:example.org")
	app.Advance(0)
	app.Press("label:Search this room")
	app.Advance(0)
	requireRoomScope("!dup1:example.org")
	if a.rightPane.Get() == "search" {
		t.Fatal("header search button must not open legacy search right pane")
	}
	app.Key("mod+f")
	app.Advance(0)

	// Running the command-palette room search keeps the palette open with the room filter.
	app.Key("mod+shift+p")
	app.Advance(0)
	app.Type("id:global-search-input", "Search this room")
	app.Advance(0)
	app.Key("enter")
	app.Advance(0)
	requireRoomScope("!dup1:example.org")
	app.Key("mod+f")
	app.Advance(0)

	const unnamed = "!h-ZPMH1wxhZOrFEEUgAxWso8QWjfCnG8BJ2JJKNWA4k"
	st.WithLock(func(s *state.Store) { s.Rooms[unnamed] = &state.Room{ID: unnamed, Name: unnamed} })
	a.openRoomMessageSearch(unnamed)
	app.Advance(0)
	requireRoomScope(unnamed)
	app.Find("label:Remove Room")
	app.Press("role:radio >> text:People")
	app.Advance(0)
	if len(a.globalSearchScopes.Get()) != 0 {
		t.Fatal("switching to People kept a message scope")
	}
	app.Key("mod+k")
	app.Advance(0)

	// Mod+F with no room open falls back to unfiltered message search.
	a.deselectRoom()
	app.Advance(0)
	app.Key("mod+f")
	app.Advance(0)
	if !a.globalSearchOpen.Get() || a.globalSearchMode.Get() != paletteMessages || a.globalSearchQuery.Get() != "" || len(a.globalSearchScopes.Get()) != 0 {
		t.Fatalf("mod+f without room: open=%v query=%q", a.globalSearchOpen.Get(), a.globalSearchQuery.Get())
	}
	app.Key("mod+f")
	app.Advance(0)

	// Mod+F must not open while another modal covers the window.
	a.settingsOpen.Set(true)
	app.Advance(0)
	app.Key("mod+f")
	app.Advance(0)
	if a.globalSearchOpen.Get() {
		t.Fatal("mod+f opened palette while settings modal was open")
	}
}
