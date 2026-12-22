package matrix

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

func TestMemberLabel(t *testing.T) {
	t.Parallel()
	const uid = id.UserID("@alice:example.org")
	cases := []struct {
		name   string
		raw    string
		others int
		want   string
	}{
		{"unique", "Alice", 0, "Alice"},
		{"clash", "Alice", 1, "Alice (@alice:example.org)"},
		{"no name", "", 0, "@alice:example.org"},
		{"only blanks", " \u200b\u2800 ", 0, "@alice:example.org"},
		{"own user ID", "@alice:example.org", 0, "@alice:example.org"},
		{"looks like another user ID", "@bob:example.org", 0, "@bob:example.org (@alice:example.org)"},
		{"fullwidth user ID", "＠bob：example.org", 0, "＠bob：example.org (@alice:example.org)"},
		{"override is dropped", "\u202eecilA", 0, "ecilA (@alice:example.org)"},
		{"isolate is dropped", "\u2067Alice\u2069", 0, "Alice (@alice:example.org)"},
		{"mark keeps name", "Alice\u200f", 0, "Alice\u200f (@alice:example.org)"},
		{"email is no user ID", "alice@example.org", 0, "alice@example.org"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := memberLabel(uid, c.raw, c.others); got != c.want {
				t.Fatalf("memberLabel(%q, %d) = %q, want %q", c.raw, c.others, got, c.want)
			}
		})
	}
}

func TestMemberNameKeyFoldsLookAlikes(t *testing.T) {
	t.Parallel()
	same := []string{"Alice", "alice", "ALICE", "Alicé", "Ａｌｉｃｅ", "Al\u200bice", " Alice ", "A l i c e", "Alice\u202e"}
	for _, name := range same {
		if got := memberNameKey(name); got != memberNameKey("Alice") {
			t.Errorf("memberNameKey(%q) = %q, want it to match Alice", name, got)
		}
	}
	for _, name := range []string{"Alicia", "Bob", "爱丽丝"} {
		if memberNameKey(name) == memberNameKey("Alice") {
			t.Errorf("memberNameKey(%q) matches Alice", name)
		}
	}
	if memberNameKey("爱丽丝") == "" {
		t.Error("a Chinese name folds to nothing")
	}
}

func newMemberNamesService(t *testing.T) (*Service, id.RoomID) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
	})
	return &Service{store: st, memberNames: make(map[id.RoomID]map[id.UserID]memberMeta)}, "!room:example.org"
}

func ingestMembers(svc *Service, roomID id.RoomID, evts ...*database.Event) {
	for _, ev := range evts {
		ev.RoomID = roomID
	}
	svc.ingestRoomState(roomID, evts)
}

func memberLabels(svc *Service, roomID id.RoomID) map[id.UserID]string {
	out := make(map[id.UserID]string)
	svc.store.WithRLock(func(st *state.Store) {
		for _, m := range st.Members[roomID] {
			out[m.UserID] = m.DisplayName
		}
	})
	return out
}

// The spec counts joined and invited members. A member who left, was banned
// or asks to join gets the user ID beside a name a current member has, but
// does not make that member's name ambiguous.
func TestMemberNamesClashAmongJoinedAndInvited(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	ingestMembers(svc, rid,
		memberEvent("@a1:example.org", 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a2:example.org", 2, `{"membership":"invite","displayname":"alice"}`),
		memberEvent("@bob:example.org", 3, `{"membership":"join","displayname":"Bob"}`),
		memberEvent("@gone:example.org", 4, `{"membership":"leave","displayname":"Bob"}`),
		memberEvent("@knock:example.org", 5, `{"membership":"knock","displayname":"Bob"}`),
		memberEvent("@nameless:example.org", 6, `{"membership":"join"}`),
	)

	want := map[id.UserID]string{
		"@a1:example.org":       "Alice (@a1:example.org)",
		"@a2:example.org":       "alice (@a2:example.org)",
		"@bob:example.org":      "Bob",
		"@nameless:example.org": "@nameless:example.org",
	}
	got := memberLabels(svc, rid)
	if len(got) != len(want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	for uid, name := range want {
		if got[uid] != name {
			t.Errorf("member %s = %q, want %q", uid, got[uid], name)
		}
		if r := svc.resolveMemberName(rid, uid); r != name {
			t.Errorf("resolveMemberName(%s) = %q, want %q", uid, r, name)
		}
	}
	for uid, name := range map[id.UserID]string{
		"@gone:example.org":  "Bob (@gone:example.org)",
		"@knock:example.org": "Bob (@knock:example.org)",
	} {
		if r := svc.resolveMemberName(rid, uid); r != name {
			t.Errorf("resolveMemberName(%s) = %q, want %q", uid, r, name)
		}
	}
	svc.initFeatures()
	if got := svc.calls.MemberDisplayName(rid, "@nameless:example.org"); got != "" {
		t.Errorf("MemberDisplayName of a member without a name = %q, want empty", got)
	}
}

// A clash that starts or ends relabels the other member too, on everything
// already shown: messages, replies, status rows, redactions, pins, receipts
// and the room's preview.
func TestMemberNamesFollowJoinsLeavesAndRenames(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	alice := id.UserID("@alice:example.org")
	carol := id.UserID("@carol:example.org")
	ingestMembers(svc, rid,
		memberEvent(alice, 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent(carol, 2, `{"membership":"join","displayname":"Carol"}`),
	)
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[rid] = &state.Room{ID: rid}
		st.Timelines[rid] = []*state.Message{
			{EventID: "$status", RoomID: rid, Sender: carol, SenderName: "Carol", IsStatus: true,
				StatusKind: state.StatusMemberKicked, StatusTarget: alice, StatusTargetName: "Alice"},
			{EventID: "$gone", RoomID: rid, Sender: carol, SenderName: "Carol", IsRedacted: true,
				RedactedBySender: alice, RedactedByName: "Alice"},
			{EventID: "$reply", RoomID: rid, Sender: carol, SenderName: "Carol", Body: "hi",
				ReplyTo: &state.ReplyRef{EventID: "$hello", Sender: alice, SenderName: "Alice"}},
			{EventID: "$hello", RoomID: rid, Sender: alice, SenderName: "Alice", Body: "hello", MsgType: "m.text",
				Timestamp: time.UnixMilli(10)},
		}
		st.PinnedMessages[rid] = []state.PinnedMessage{{EventID: "$hello", Sender: alice, SenderName: "Alice"}}
		st.ReadReceipts[rid] = map[id.UserID]state.Receipt{alice: {UserID: alice, EventID: "$hello", Display: "Alice"}}
	})

	check := func(step, want string) {
		t.Helper()
		if got := memberLabels(svc, rid)[alice]; got != want {
			t.Errorf("%s: member list says %q, want %q", step, got, want)
		}
		svc.store.WithRLock(func(st *state.Store) {
			tl := st.Timelines[rid]
			if got := tl[0].StatusTargetName; got != want {
				t.Errorf("%s: status target %q, want %q", step, got, want)
			}
			if got := tl[1].RedactedByName; got != want {
				t.Errorf("%s: redacted by %q, want %q", step, got, want)
			}
			if got := tl[2].ReplyTo.SenderName; got != want {
				t.Errorf("%s: reply sender %q, want %q", step, got, want)
			}
			if got := tl[3].SenderName; got != want {
				t.Errorf("%s: sender %q, want %q", step, got, want)
			}
			if got := st.PinnedMessages[rid][0].SenderName; got != want {
				t.Errorf("%s: pinned sender %q, want %q", step, got, want)
			}
			if got := st.ReadReceipts[rid][alice].Display; got != want {
				t.Errorf("%s: receipt %q, want %q", step, got, want)
			}
			if got := st.Rooms[rid].Preview.SenderName; got != want {
				t.Errorf("%s: room preview sender %q, want %q", step, got, want)
			}
		})
	}

	mallory := id.UserID("@mallory:evil.example")
	ingestMembers(svc, rid, memberEvent(mallory, 3, `{"membership":"join","displayname":"ALİCE"}`))
	// The dotted capital I folds to i plus a combining dot, which is dropped.
	check("same name joins", "Alice (@alice:example.org)")
	if got := svc.resolveMemberName(rid, mallory); got != "ALİCE (@mallory:evil.example)" {
		t.Errorf("newcomer = %q", got)
	}

	ingestMembers(svc, rid, memberEvent(mallory, 4, `{"membership":"join","displayname":"Mallory"}`))
	check("other renames", "Alice")

	ingestMembers(svc, rid, memberEvent(mallory, 5, `{"membership":"invite","displayname":"Alice"}`))
	check("same name invited", "Alice (@alice:example.org)")

	ingestMembers(svc, rid, memberEvent(mallory, 6, `{"membership":"leave","displayname":"Alice"}`))
	check("other leaves", "Alice")

	ingestMembers(svc, rid, memberEvent(carol, 7, `{"membership":"join","displayname":"Alice"}`))
	check("member renames into a clash", "Alice (@alice:example.org)")

	ingestMembers(svc, rid, memberEvent(carol, 8, `{"membership":"ban","displayname":"Alice"}`))
	check("other is banned", "Alice")
}

// A joined member who drops their name shows their user ID and no longer
// holds the old name against anyone.
func TestMemberNamesDroppedNameFreesIt(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	ingestMembers(svc, rid,
		memberEvent("@a1:example.org", 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a2:example.org", 2, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a2:example.org", 3, `{"membership":"join"}`),
	)
	got := memberLabels(svc, rid)
	if got["@a1:example.org"] != "Alice" || got["@a2:example.org"] != "@a2:example.org" {
		t.Fatalf("members = %v", got)
	}
}

// Leaving keeps the old name for history, as before.
func TestMemberNamesLeaveKeepsName(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	ingestMembers(svc, rid,
		memberEvent("@a1:example.org", 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a1:example.org", 2, `{"membership":"leave"}`),
	)
	if got := svc.resolveMemberName(rid, "@a1:example.org"); got != "Alice" {
		t.Fatalf("left member = %q, want Alice", got)
	}
}

// Forgetting a room's members forgets its name counts too.
func TestMemberNamesDropRoom(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	ingestMembers(svc, rid,
		memberEvent("@a1:example.org", 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a2:example.org", 2, `{"membership":"join","displayname":"Alice"}`),
	)
	svc.mu.Lock()
	svc.dropMemberNamesLocked(rid)
	svc.mu.Unlock()
	ingestMembers(svc, rid, memberEvent("@a1:example.org", 3, `{"membership":"join","displayname":"Alice"}`))
	if got := svc.resolveMemberName(rid, "@a1:example.org"); got != "Alice" {
		t.Fatalf("after reload = %q, want Alice", got)
	}
}

// Turning disambiguation off drops the user ID a shared name gets, on the
// member list and loaded messages alike, but keeps it on a name posing as a
// user ID.
func TestSetNameDisambiguationRelabels(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	alice := id.UserID("@alice:example.org")
	ingestMembers(svc, rid,
		memberEvent(alice, 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@a2:example.org", 2, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@spoof:example.org", 3, `{"membership":"join","displayname":"@bob:example.org"}`),
	)
	svc.store.WithLock(func(st *state.Store) {
		st.Timelines[rid] = []*state.Message{{EventID: "$hello", RoomID: rid, Sender: alice, SenderName: "Alice (@alice:example.org)"}}
	})

	check := func(step, aliceWant string) {
		t.Helper()
		got := memberLabels(svc, rid)
		if got[alice] != aliceWant {
			t.Errorf("%s: member %q, want %q", step, got[alice], aliceWant)
		}
		if want := "@bob:example.org (@spoof:example.org)"; got["@spoof:example.org"] != want {
			t.Errorf("%s: spoofing member %q, want %q", step, got["@spoof:example.org"], want)
		}
		svc.store.WithRLock(func(st *state.Store) {
			if got := st.Timelines[rid][0].SenderName; got != aliceWant {
				t.Errorf("%s: sender %q, want %q", step, got, aliceWant)
			}
		})
	}

	svc.SetNameDisambiguation(false)
	check("off", "Alice")
	svc.SetNameDisambiguation(true)
	check("on", "Alice (@alice:example.org)")
}

// A room where every name is unique keeps its member list and messages when
// the setting flips, since no label there depends on it.
func TestSetNameDisambiguationSkipsRoomsWithoutClash(t *testing.T) {
	t.Parallel()
	svc, rid := newMemberNamesService(t)
	ingestMembers(svc, rid,
		memberEvent("@alice:example.org", 1, `{"membership":"join","displayname":"Alice"}`),
		memberEvent("@bob:example.org", 2, `{"membership":"join","displayname":"Bob"}`),
	)
	var before uint64
	svc.store.WithRLock(func(st *state.Store) { before = st.MembersRev[rid] })

	svc.SetNameDisambiguation(false)

	svc.store.WithRLock(func(st *state.Store) {
		if got := st.MembersRev[rid]; got != before {
			t.Errorf("MembersRev = %d, want %d", got, before)
		}
	})
}
