// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/uia"
	"crychic/internal/state"
)

func TestLogoutLeavesCallBeforeTokenEnds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, revoke string
		logout       func(*AccountManager, *Service, context.Context) error
	}{
		{"logout", "/logout", func(_ *AccountManager, s *Service, ctx context.Context) error { return s.Logout(ctx) }},
		{"logout-all", "/logout/all", func(_ *AccountManager, s *Service, ctx context.Context) error { return s.LogoutAll(ctx) }},
		{"deactivate", "/account/deactivate", func(_ *AccountManager, s *Service, ctx context.Context) error {
			return s.DeactivateAccount(ctx, false, &uia.Auth{Session: "S", Password: "right"})
		}},
		{"remove", "/logout", func(m *AccountManager, _ *Service, ctx context.Context) error {
			_, err := m.LogoutAccount(ctx, "a")
			return err
		}},
	} {
		for _, answer := range []string{"accepted", "refused", "stalled"} {
			t.Run(tc.name+"/"+answer, func(t *testing.T) {
				t.Parallel()
				var mu sync.Mutex
				var got []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					record := func(what string) {
						mu.Lock()
						defer mu.Unlock()
						got = append(got, what)
					}
					switch {
					case strings.HasSuffix(r.URL.Path, tc.revoke):
						record("revoke")
					case strings.Contains(r.URL.Path, "/send/") && strings.Contains(string(body), `"membership":"leave"`):
						record("leave")
						switch answer {
						case "refused":
							http.Error(w, "{}", http.StatusForbidden)
							return
						case "stalled":
							<-r.Context().Done()
							return
						}
					}
					_, _ = io.WriteString(w, `{"event_id":"$sent","delay_id":"d1"}`)
				}))
				t.Cleanup(srv.Close)
				m, _ := loadedAccounts(t)
				s := m.Session("a").Service
				session := joinTestCall(t, s, srv.URL)

				if err := tc.logout(m, s, t.Context()); err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				defer mu.Unlock()
				if leave, revoke := slices.Index(got, "leave"), slices.Index(got, "revoke"); leave < 0 || revoke < leave {
					t.Fatalf("requests = %q, want the leave before the token ends", got)
				}
				select {
				case <-session.LoggedOut:
				default:
					t.Fatal("the call was not told about the logout")
				}
				if s.calls.ActiveCall() != nil {
					t.Fatal("call kept after logout")
				}
			})
		}
	}
}

func joinTestCall(t *testing.T, s *Service, server string) *calls.CallSession {
	t.Helper()
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!r:example.org")
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	cli := s.client.Client
	cli.HomeserverURL, cli.AccessToken = u, "token"
	cli.SpecVersions = &mautrix.RespVersions{
		Versions:         []mautrix.SpecVersion{mautrix.SpecV119},
		UnstableFeatures: map[string]bool{"org.matrix.msc4143.stable": true, "org.matrix.msc4195.stable": true, "org.matrix.msc4354": true},
	}
	s.caps.mu.Lock()
	s.caps.value.DelayedEvents = delayed.Support{API: delayed.Stable, MaxDelay: time.Hour}
	s.caps.mu.Unlock()
	s.store.WithLock(func(st *state.Store) { st.Rooms[room] = &state.Room{ID: room} })
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	key := event.RTCCallSlotID
	row, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: "$slot", Sender: "@a:example.org", Type: rtcwire.Stable.Slot, StateKey: &key,
		Timestamp: jsontime.UM(time.Now()), Content: []byte(`{"status":"open","application":{"type":"m.call"}}`), Unsigned: []byte("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CurrentState.Set(ctx, room, event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, key, row, ""); err != nil {
		t.Fatal(err)
	}
	session, err := s.calls.BeginCallWithRoute(ctx, room, calls.CallRouteDirect)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Announce(ctx); err != nil {
		t.Fatal(err)
	}
	return session
}
