// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"crychic/internal/matrix/identity"
)

type fakeEmailNotify struct {
	mu      sync.Mutex
	enabled []string
	sets    []string
}

func (f *fakeEmailNotify) EmailNotificationAddresses(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.enabled), nil
}

func (f *fakeEmailNotify) SetEmailNotifications(_ context.Context, address string, on bool, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled = slices.DeleteFunc(f.enabled, func(s string) bool { return s == address })
	if on {
		f.enabled = append(f.enabled, address)
		f.sets = append(f.sets, "on "+address)
	} else {
		f.sets = append(f.sets, "off "+address)
	}
	return nil
}

func TestEmailNotifications(t *testing.T) {
	fake := &fakeEmailNotify{enabled: []string{"work@example.org"}}
	a, app := newAccountTestApp(t, withThreePIDs(newFakeThreePIDs(
		identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "home@example.org"},
		identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "work@example.org"},
		identity.ThreePID{Medium: identity.ThreePIDPhone, Address: "15550100"},
	)), func(a *App) { a.emailNotifyAPI = fake })
	a.openSettingsTab("notifications")
	waitUntil(t, app, "email group shown", func() bool { return app.Exists("id:settings-email-notifications") })
	requireTexts(t, app, "Email", "home@example.org", "work@example.org")
	if slices.Contains(app.Texts(), "+15550100") {
		t.Fatal("phone numbers get no email")
	}

	group := "id:settings-email-notifications"
	app.Press(group + " >> role:switch >> nth=0")
	waitUntil(t, app, "home enabled", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.sets) == 1
	})
	app.Settle()
	app.Press(group + " >> role:switch >> nth=1")
	waitUntil(t, app, "work disabled", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.sets) == 2
	})
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !slices.Equal(fake.sets, []string{"on home@example.org", "off work@example.org"}) {
		t.Fatalf("sets = %v", fake.sets)
	}
}

func TestEmailNotificationsHiddenWithoutEmail(t *testing.T) {
	a, app := newAccountTestApp(t, withThreePIDs(newFakeThreePIDs(
		identity.ThreePID{Medium: identity.ThreePIDPhone, Address: "15550100"},
	)), func(a *App) { a.emailNotifyAPI = &fakeEmailNotify{} })
	a.openSettingsTab("notifications")
	app.Settle()
	if app.Exists("id:settings-email-notifications") {
		t.Fatal("accounts without an email address get no email group")
	}
}
