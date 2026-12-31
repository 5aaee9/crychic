// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestUserDetailsNativeDevicesHeader(t *testing.T) {
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", HeaderHeight: 44}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, nil)
	a.getUserEncryptionInfoFn = func(context.Context, id.UserID) (*matrix.UserEncryptionInfo, error) {
		return &matrix.UserEncryptionInfo{Devices: []matrix.UserDeviceInfo{{DeviceID: "BOB", Name: "Bob's phone"}}}, nil
	}
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob", InRoom: true})
	const devices = `role:dialog >> text:"Devices"`
	waitUntil(t, app, "devices row", func() bool { return app.Exists(devices) })
	app.Press(devices)
	app.Settle()
	if h := app.Find("id:user-details-page-devices").Screen; h.HeaderHidden || h.Title != "Devices" || !h.CanGoBack || h.BackHidden {
		t.Fatalf("devices header = %+v", h)
	}
	app.Find("id:user-details-page-devices >> text:Bob's phone")
	if app.Exists("role:dialog >> label:Back") || app.Exists(`id:user-details-page-devices >> text:"Devices"`) {
		t.Fatal("devices page still has a custom back button or title")
	}
	app.Back()
	app.Settle()
	if !app.Find("id:user-details-page-profile").Screen.HeaderHidden || len(app.Query("role:dialog >> label:Back")) != 1 {
		t.Fatal("expected just the profile's floating back button")
	}
	app.Press("role:dialog >> label:Back")
	app.Settle()
	if a.userDetailsID.Get() != "" {
		t.Fatal("profile back did not close user details")
	}
}

func TestUserDetailsFullScreenOnPhone(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, nil)
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob", InRoom: true})
	settleMobileFullScreenDialog(t, app)

	frame := app.Find("role:dialog >> role:dialog").WindowFrame()
	if frame != (core.Bounds{Size: core.Size{Width: 390, Height: 844}}) {
		t.Fatalf("user profile frame = %+v, want full phone window", frame)
	}
	backBtn := app.Find(`role:dialog >> label:"Back"`)
	if backBtn.WindowFrame().Origin.X > 24 {
		t.Fatalf("user profile back button x = %v, want on the left", backBtn.WindowFrame().Origin.X)
	}
	if app.Exists(`role:dialog >> label:"Close"`) {
		t.Fatal("user profile in mobile mode should not show a Close button")
	}
	app.Back()
	app.Settle()
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("user profile stayed open for %q after Back", got)
	}
}

func TestUserDetailsProfileName(t *testing.T) {
	const uid = "@bob:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob (" + uid + ")", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)
	requireTexts(t, app, "Bob", uid)
	idsWithName := len(app.Query("text:" + uid))

	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: uid, InRoom: true})
	app.Advance(0)
	requireTexts(t, app, uid)
	if got := len(app.Query("text:" + uid)); got != idsWithName {
		t.Fatalf("ID occurrences without a nickname = %d, with nickname = %d", got, idsWithName)
	}
}

func TestUserDetailsAvatarOpensReadOnlyLightbox(t *testing.T) {
	const uid = "@bob:example.org"
	const avatarMXC = "mxc://example.org/avatar"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", InRoom: true, AvatarMXC: avatarMXC})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	if got := app.Find("id:profile-avatar").Props.Role; got != core.RoleButton {
		t.Fatalf("profile avatar role = %v, want RoleButton", got)
	}
	app.Press("id:profile-avatar")
	app.Advance(0)

	got := a.profileLightbox.Get()
	if got == nil {
		t.Fatal("expected pressing user details avatar to open the lightbox")
	}
	if string(got.MXC) != avatarMXC {
		t.Fatalf("lightbox MXC = %q, want %q", got.MXC, avatarMXC)
	}
	if !got.ReadOnly {
		t.Fatal("expected user details avatar lightbox to be read-only")
	}
	if got.Caption != "Bob" {
		t.Fatalf("lightbox caption = %q, want Bob", got.Caption)
	}
	if got.Thumb != avatarMediaRef(avatarMXC) {
		t.Fatalf("lightbox thumb = %+v, want avatar media ref", got.Thumb)
	}
	if a.userDetailsID.Get() != uid {
		t.Fatalf("user details closed after opening avatar lightbox: %q", a.userDetailsID.Get())
	}

	app.Key("escape")
	app.Advance(0)
	if a.profileLightbox.Get() != nil {
		t.Fatal("expected escape to close the avatar lightbox")
	}
	if a.userDetailsID.Get() != uid {
		t.Fatalf("escape closed user details with the avatar lightbox: %q", a.userDetailsID.Get())
	}
}

func TestLightboxSenderProfileMediaReturnsToOriginal(t *testing.T) {
	img := &state.Message{EventID: "$img", Sender: "@bob:example.org", SenderName: "Bob", MsgType: "m.image", MediaMXC: "mxc://example.org/image", Body: "a.png"}
	a, app := newUserPillTimelineApp(t, img)
	a.getUserProfileFn = func(context.Context, id.UserID, id.RoomID) (matrix.UserProfile, error) {
		return matrix.UserProfile{AvatarMXC: "mxc://example.org/avatar", BannerMXC: "mxc://example.org/banner"}, nil
	}
	original := lightboxTargetFromMessage(img)
	a.lightbox.Set(original)
	app.Advance(0)
	senderPill := app.Find("id:lightbox-sender-pill").ID
	app.Press("id:lightbox-sender-pill")
	a.userDetailsData.Set(&matrix.UserDetails{UserID: img.Sender, DisplayName: img.SenderName})
	app.Advance(0)
	waitUntil(t, app, "profile media", func() bool { return a.userDetailsData.Get().AvatarMXC != "" })

	for _, media := range []string{"avatar", "banner"} {
		selector := "id:profile-" + media
		app.Press(selector)
		app.Advance(0)
		if a.lightbox.Get() != original {
			t.Fatalf("%s replaced the original media", selector)
		}
		if got := a.profileLightbox.Get(); got == nil || got.MXC != id.ContentURIString("mxc://example.org/"+media) || !got.ReadOnly {
			t.Fatalf("%s: preview = %+v", selector, got)
		}
		if media == "banner" && a.profileLightbox.origin.Get() != nil {
			t.Fatal("banner reused the zoom origin of the closing avatar")
		}
		if got := len(app.Query("role:dialog Image Preview")); got != 2 {
			t.Fatalf("%s: got %d image previews, want 2", selector, got)
		}
		app.Key("f")
		app.Advance(0)
		if len(app.Query("id:lightbox-fullscreen-controls")) != 1 || !app.Exists("id:lightbox-sender-pill") {
			t.Fatal("only the profile preview should enter fullscreen")
		}
		app.Key("escape")
		app.Advance(0)
		if a.profileLightbox.Get() == nil || app.Exists("id:lightbox-fullscreen-controls") {
			t.Fatal("first Escape should only leave fullscreen")
		}
		app.Key("escape")
		app.Advance(0)
		if a.profileLightbox.Get() != nil || a.userDetailsID.Get() != img.Sender || a.lightbox.Get() != original {
			t.Fatalf("closing %s should return to the profile above the original media", selector)
		}
	}
	app.Key("escape")
	app.Advance(0)
	if a.userDetailsID.Get() != "" || a.lightbox.Get() != original || app.Find("id:lightbox-sender-pill").ID != senderPill {
		t.Fatal("closing the profile should return to the original media")
	}
	app.Key("escape")
	app.Advance(0)
	if a.lightbox.Get() != nil {
		t.Fatal("last Escape should close the original viewer")
	}
}

func TestUserDetailsAvatarPlaceholderInert(t *testing.T) {
	const uid = "@carol:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Carol", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	avatar := app.Find("id:profile-avatar")
	if avatar.Props.Role != core.RoleNone {
		t.Fatalf("placeholder avatar role = %v, want RoleNone", avatar.Props.Role)
	}
	if avatar.Props.Label != "" {
		t.Fatalf("placeholder avatar label = %q, want empty", avatar.Props.Label)
	}
	app.Press("id:profile-avatar")
	app.Advance(0)
	if a.profileLightbox.Get() != nil {
		t.Fatal("pressing placeholder avatar opened the lightbox")
	}
}

func TestDetailsCardsKeepScrollPositionWhileClosing(t *testing.T) {
	t.Run("room", func(t *testing.T) {
		const rid = id.RoomID("!scrollroom:example.org")
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
		longTopic := strings.Repeat("Long room topic line for scrolling.\n", 25)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:      rid,
			Name:    "Scroll Room",
			Topic:   longTopic,
			Creator: "@alice:example.org",
		})
		a.detailsRoom.Set(rid)
		app.Settle()
		app.Advance(250 * time.Millisecond)

		scroll := app.Find("id:room-details-scroll")
		scrollID := scroll.ID
		app.Scroll("id:room-details-scroll", 200)
		app.Advance(0)
		scrolledY := app.Find("id:room-details-scroll").Offset.Y
		if scrolledY <= 0 {
			t.Fatalf("expected room card scrolled down, got Offset.Y=%v", scrolledY)
		}

		a.detailsRoom.Set("")
		app.Advance(50 * time.Millisecond)

		closingScroll := app.Find("id:room-details-scroll")
		if closingScroll.ID != scrollID {
			t.Fatalf("room card scroll view remounted while closing: before=%v during=%v", scrollID, closingScroll.ID)
		}
		if closingScroll.Offset.Y != scrolledY {
			t.Fatalf("room card scroll jumped during close animation: got=%v want=%v", closingScroll.Offset.Y, scrolledY)
		}

		app.Advance(300 * time.Millisecond)
		a.detailsRoom.Set(rid)
		app.Settle()
		app.Advance(250 * time.Millisecond)
		if got := app.Find("id:room-details-scroll").Offset.Y; got != 0 {
			t.Fatalf("reopened room card Offset.Y = %v, want 0", got)
		}
	})

	t.Run("user", func(t *testing.T) {
		const uid = id.UserID("@scrolluser:example.org")
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
		longBio := strings.Repeat("Long user bio line for scrolling.\n", 25)
		a.getUserProfileFn = func(context.Context, id.UserID, id.RoomID) (matrix.UserProfile, error) {
			return matrix.UserProfile{Bio: matrix.UserBio{PlainText: longBio}, TimeZone: "UTC"}, nil
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
		a.userDetailsData.Set(&matrix.UserDetails{
			UserID:      uid,
			DisplayName: "Scroll User",
			InRoom:      true,
			TimeZone:    "UTC",
		})
		a.userDetailsID.Set(uid)
		waitUntil(t, app, "user bio rendered", func() bool {
			return app.Exists("id:user-details-bio")
		})
		app.Settle()
		app.Advance(250 * time.Millisecond)

		scroll := app.Find("id:user-details-scroll")
		scrollID := scroll.ID
		app.Scroll("id:user-details-scroll", 200)
		app.Advance(0)
		scrolledY := app.Find("id:user-details-scroll").Offset.Y
		if scrolledY <= 0 {
			t.Fatalf("expected user card scrolled down, got Offset.Y=%v", scrolledY)
		}

		a.userDetailsID.Set("")
		app.Advance(50 * time.Millisecond)

		closingScroll := app.Find("id:user-details-scroll")
		if closingScroll.ID != scrollID {
			t.Fatalf("user card scroll view remounted while closing: before=%v during=%v", scrollID, closingScroll.ID)
		}
		if closingScroll.Offset.Y != scrolledY {
			t.Fatalf("user card scroll jumped during close animation: got=%v want=%v", closingScroll.Offset.Y, scrolledY)
		}
		if !app.Exists("id:user-details-bio") {
			t.Fatal("user bio vanished during close animation")
		}

		app.Advance(300 * time.Millisecond)
		a.userDetailsID.Set(uid)
		app.Settle()
		if got := app.Find("id:user-details-scroll").Offset.Y; got != 0 {
			t.Fatalf("reopened user card Offset.Y = %v, want 0", got)
		}
	})
}

func TestUserDetailsOpensImmediatelyWhileAsyncFetchesPending(t *testing.T) {
	const uid = id.UserID("@alice:example.org")
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())

	gate := make(chan struct{})
	a.getUserProfileFn = func(context.Context, id.UserID, id.RoomID) (matrix.UserProfile, error) {
		<-gate
		return matrix.UserProfile{Bio: matrix.UserBio{PlainText: "Async bio"}, TimeZone: "Asia/Tokyo"}, nil
	}
	a.mutualRoomsFn = func(context.Context, id.UserID) (*matrix.MutualRoomsResult, error) {
		<-gate
		return &matrix.MutualRoomsResult{
			TotalCount: 1,
			Rooms:      []matrix.MutualRoom{{RoomID: "!r1:example.org", Name: "Lounge", Abbr: "L"}},
		}, nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      uid,
		DisplayName: "Alice",
		Abbr:        "A",
		InRoom:      true,
	})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	// Dialog opens at 0ms with local info; no blocking floating loading overlay.
	if len(app.Query("id:user-details-loading")) != 0 {
		t.Fatal("user details must not render a blocking loading overlay")
	}
	app.Find("id:user-details-scroll")
	requireTexts(t, app, "Alice", string(uid))

	// Even past the old overlay delay, the dialog stays open with no overlay.
	app.Advance(loadingOverlayDelay + 50*time.Millisecond)
	if len(app.Query("id:user-details-loading")) != 0 {
		t.Fatal("user details loading overlay appeared while dialog was open")
	}

	// Releasing async fetches populates bio, local time, and mutual rooms in place.
	close(gate)
	waitUntil(t, app, "async user details populated", func() bool {
		return app.Exists("id:user-details-bio") &&
			app.Exists("id:user-details-local-time") &&
			app.Exists("id:mutual-room-row-!r1:example.org")
	})
}

func TestUserDetailsCancelsProfileOnRoomChangeAndClose(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	loads := make(chan context.Context, 2)
	a.getUserProfileFn = func(ctx context.Context, _ id.UserID, _ id.RoomID) (matrix.UserProfile, error) {
		loads <- ctx
		<-ctx.Done()
		return matrix.UserProfile{}, ctx.Err()
	}
	open := func(roomID id.RoomID) context.Context {
		t.Helper()
		openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob", RoomID: roomID})
		waitUntil(t, app, "profile request", func() bool { return len(loads) > 0 })
		return <-loads
	}

	first := open("!r1:example.org")
	second := open("!r2:example.org")
	if !errors.Is(first.Err(), context.Canceled) || second.Err() != nil {
		t.Fatalf("profile contexts after room change: first=%v second=%v", first.Err(), second.Err())
	}
	a.userDetailsID.Set("")
	app.Advance(0)
	if !errors.Is(second.Err(), context.Canceled) {
		t.Fatalf("profile context after close: %v", second.Err())
	}
}

func TestUserDetailsOmitsDuplicateUserIDAndEmptyProfileGroup(t *testing.T) {
	const uid = id.UserID("@bob:example.org")
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      uid,
		DisplayName: "Bob",
		Abbr:        "B",
		InRoom:      true,
	})
	a.userDetailsID.Set(uid)
	app.Settle()

	if got := len(app.Query("role:dialog >> text:" + string(uid))); got != 1 {
		t.Fatalf("user ID occurrences = %d, want 1 (hero only)", got)
	}
	if app.Exists(`role:dialog >> text:"User ID"`) {
		t.Fatal("duplicate User ID row still rendered")
	}
	if app.Exists(`role:dialog >> text:"Profile"`) {
		t.Fatal("empty Profile group still rendered")
	}
	app.Find(`role:dialog >> label:"Copy user ID"`)
	app.Find(`role:dialog >> label:"Show QR Code"`)
}
