// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func TestThirdPartyInviteStatusSpansAndLocale(t *testing.T) {
	actorPill := core.Text{Content: "ACTOR_PILL"}

	cases := []struct {
		name   string
		msg    *state.Message
		enText string
		zhText string
	}{
		{
			name: "active with display name",
			msg: &state.Message{
				IsStatus:    true,
				StatusKind:  state.StatusThirdPartyInvite,
				Sender:      "@alice:example.org",
				SenderName:  "Alice",
				StatusValue: "b...@example.org",
			},
			enText: "Alice sent an invitation to b...@example.org",
			zhText: "Alice 向 b...@example.org 发送了邀请",
		},
		{
			name: "active generic",
			msg: &state.Message{
				IsStatus:   true,
				StatusKind: state.StatusThirdPartyInvite,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
			},
			enText: "Alice sent an invitation",
			zhText: "Alice 发送了一份邀请",
		},
		{
			name: "revoked with display name",
			msg: &state.Message{
				IsStatus:    true,
				StatusKind:  state.StatusThirdPartyInviteRevoked,
				Sender:      "@alice:example.org",
				SenderName:  "Alice",
				StatusValue: "b...@example.org",
			},
			enText: "Alice revoked the invitation for b...@example.org",
			zhText: "Alice 撤回了对 b...@example.org 的邀请",
		},
		{
			name: "revoked generic",
			msg: &state.Message{
				IsStatus:   true,
				StatusKind: state.StatusThirdPartyInviteRevoked,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
			},
			enText: "Alice revoked an invitation",
			zhText: "Alice 撤回了一份邀请",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enMsgs := locales.In("en")
			if got := formatStatusPlainText(enMsgs, tc.msg); got != tc.enText {
				t.Fatalf("en plain = %q, want %q", got, tc.enText)
			}
			zhMsgs := locales.In("zh-Hans")
			if got := formatStatusPlainText(zhMsgs, tc.msg); got != tc.zhText {
				t.Fatalf("zh plain = %q, want %q", got, tc.zhText)
			}
			spans := buildStatusSpans(enMsgs, tc.msg, actorPill, nil)
			inlineCount := 0
			var textParts []string
			for _, sp := range spans {
				if sp.Attachment != nil {
					inlineCount++
				} else {
					textParts = append(textParts, sp.Content)
				}
			}
			if inlineCount != 1 {
				t.Fatalf("inline pill count = %d, want 1 (sender only)", inlineCount)
			}
			if tc.msg.StatusValue != "" && !strings.Contains(strings.Join(textParts, ""), tc.msg.StatusValue) {
				t.Fatalf("plain text parts %q missing %q", textParts, tc.msg.StatusValue)
			}
		})
	}
}

func newPendingInvitesTestApp(t *testing.T, caps matrix.RoomModerationCaps, revokeErr error) (*App, *nsgotest.App, func() []string) {
	t.Helper()
	a, app := newMutualRoomsUITestApp(t, "en-US")
	var mu sync.Mutex
	pending := []roomstate.ThirdPartyInvite{
		{Token: "tok1", DisplayName: "b...@example.org", Sender: "@alice:example.org", SenderName: "Alice"},
		{Token: "tok2", DisplayName: "c...@example.org", Sender: "@alice:example.org", SenderName: "Alice"},
	}
	var calls []string
	a.thirdPartyInviteHooks = &thirdPartyInviteTestHooks{
		invites: func(roomID id.RoomID) []roomstate.ThirdPartyInvite {
			if roomID != "!r1:example.org" {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(pending)
		},
		caps: func(id.RoomID) matrix.RoomModerationCaps { return caps },
		revoke: func(_ context.Context, roomID id.RoomID, token string) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, string(roomID)+" "+token)
			if revokeErr != nil {
				return revokeErr
			}
			pending = slices.DeleteFunc(pending, func(inv roomstate.ThirdPartyInvite) bool { return inv.Token == token })
			return nil
		},
	}
	a.NotifyStateChanged()
	a.openRightPane("members")
	app.Advance(0)
	return a, app, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestPendingThirdPartyInvitesDialogAndRevoke(t *testing.T) {
	a, app, calls := newPendingInvitesTestApp(t, matrix.RoomModerationCaps{CanInvite: true}, nil)

	requireTexts(t, app, "2 pending invitations")
	app.Press("id:members-pending-invites")
	app.Settle()

	if got, _ := modalPayload[id.RoomID](a, "pending-invites"); got != "!r1:example.org" {
		t.Fatalf("pending-invites room = %q, want !r1:example.org", got)
	}
	requireTexts(t, app, "Pending Invitations", "b...@example.org", "c...@example.org", "Invited by Alice", "Revoke")

	app.Press("id:pending-invite-tok1 >> text:Revoke")
	waitUntil(t, app, "revoked tok1", func() bool {
		return len(calls()) == 1 && !slices.Contains(app.Texts(), "b...@example.org")
	})
	requireTexts(t, app, "c...@example.org", "Revoked invitation for b...@example.org")

	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	requireTexts(t, app, "待处理邀请", "撤回", "由 Alice 邀请")
}

func TestPendingThirdPartyInvitesHidesRevokeWithoutPermission(t *testing.T) {
	_, app, _ := newPendingInvitesTestApp(t, matrix.RoomModerationCaps{CanInvite: false}, nil)

	app.Press("id:members-pending-invites")
	app.Settle()
	requireTexts(t, app, "Pending Invitations", "b...@example.org")
	if slices.Contains(app.Texts(), "Revoke") {
		t.Fatalf("Revoke button should be hidden when CanInvite is false: %q", app.Texts())
	}
}

func TestPendingThirdPartyInvitesRevokeFailureKeepsRow(t *testing.T) {
	_, app, calls := newPendingInvitesTestApp(t, matrix.RoomModerationCaps{CanInvite: true}, errors.New("forbidden"))

	app.Press("id:members-pending-invites")
	app.Settle()
	app.Press("id:pending-invite-tok1 >> text:Revoke")
	waitUntil(t, app, "revoke error toast", func() bool {
		return len(calls()) == 1 && slices.Contains(app.Texts(), "Could not revoke invitation: forbidden")
	})
	requireTexts(t, app, "b...@example.org")
}

func TestInviteDialogMatrixIDAndEmailRouting(t *testing.T) {
	api := &fakeIdentityServerAPI{
		cfg: state.IdentityServerState{
			Mode:    state.IdentityServerConfigured,
			BaseURL: "https://vector.im",
		},
		requireTerms: false,
	}
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.identityServerAPI = api

	var mu sync.Mutex
	var calls []string
	var nextErr error
	a.inviteTargetFn = func(_ context.Context, roomID id.RoomID, target, locale string) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, string(roomID)+"|"+target+"|"+locale)
		err := nextErr
		nextErr = nil
		return err
	}

	// 1. Matrix ID submission works unchanged.
	a.openInviteDialog("!r1:example.org")
	app.Settle()
	requireTexts(t, app, "Invite to Room", "Matrix ID or Email Address")
	app.Type("id:invite-target-entry >> role:textbox >> nth=0", "@bob:example.org")
	app.Settle()
	app.Press("id:invite-submit")
	waitUntil(t, app, "matrix id invited", func() bool {
		return !a.hasModal("invite-user") && a.toastText.Get() == "Invited @bob:example.org"
	})

	// 2. Failed email submission preserves input and shows error.
	nextErr = errors.New("not allowed")
	a.openInviteDialog("!r1:example.org")
	app.Settle()
	app.Type("id:invite-target-entry >> role:textbox >> nth=0", "bob@example.org")
	app.Settle()
	app.Press("id:invite-submit")
	waitUntil(t, app, "error shown", func() bool {
		return slices.Contains(app.Texts(), "not allowed")
	})
	if got, _ := modalPayload[id.RoomID](a, "invite-user"); got != "!r1:example.org" {
		t.Fatal("invite dialog should stay open on error")
	}

	// 3. Terms error opens terms dialog and retries invite upon agreement.
	nextErr = &identity.IdentityTermsRequiredError{
		ServerURL: "https://vector.im",
		Policies:  []identity.IdentityPolicy{{ID: "privacy", Version: "1", Name: "Privacy Policy", URL: "https://vector.im/privacy"}},
	}
	app.Press("id:invite-submit")
	waitUntil(t, app, "terms prompt opens", func() bool {
		return slices.Contains(app.Texts(), "Identity Server Terms")
	})
	app.Press("id:identity-terms-agree")
	waitUntil(t, app, "invite retried after terms", func() bool {
		return !a.hasModal("invite-user") && a.toastText.Get() == "Invited bob@example.org"
	})

	mu.Lock()
	gotCalls := slices.Clone(calls)
	mu.Unlock()
	if len(gotCalls) != 4 {
		t.Fatalf("calls = %v, want 4", gotCalls)
	}
	if gotCalls[0] != "!r1:example.org|@bob:example.org|en" {
		t.Fatalf("call[0] = %q", gotCalls[0])
	}
	if gotCalls[3] != "!r1:example.org|bob@example.org|en" {
		t.Fatalf("call[3] = %q", gotCalls[3])
	}
}

func TestInviteDialogEmailMissingIdentityServerGuidance(t *testing.T) {
	api := &fakeIdentityServerAPI{
		cfg: state.IdentityServerState{Mode: state.IdentityServerUnset},
	}
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.identityServerAPI = api

	a.openInviteDialog("!r1:example.org")
	app.Settle()
	app.Type("id:invite-target-entry >> role:textbox >> nth=0", "bob@example.org")
	app.Settle()

	requireTexts(t, app, "Connect an identity server in Account settings to invite by email.", "Account Settings")

	// Opening Account settings switches to the account tab without clearing invite dialog or input.
	app.Press("id:invite-open-account")
	app.Settle()
	if !a.settingsOpen.Get() || a.settingsTab.Get() != "account" {
		t.Fatalf("settingsOpen=%v tab=%q, want open account", a.settingsOpen.Get(), a.settingsTab.Get())
	}
	if got, _ := modalPayload[id.RoomID](a, "invite-user"); got != "!r1:example.org" {
		t.Fatal("invite dialog should remain ready underneath settings")
	}

	// Verify Chinese locale text as well.
	a.settingsOpen.Set(false)
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	requireTexts(t, app, "Matrix ID 或邮箱地址", "请在账号设置中连接身份服务器后再通过邮箱邀请。", "账号设置")
}

func TestFormatInviteErrorsAndSlashUsage(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	if got := formatMatrixError(en, identity.ErrInvalidEmail); got != en.ErrInvalidEmail() {
		t.Fatalf("en ErrInvalidEmail = %q", got)
	}
	if got := formatMatrixError(zh, identity.ErrInvalidEmail); got != zh.ErrInvalidEmail() {
		t.Fatalf("zh ErrInvalidEmail = %q", got)
	}
	enUsage, enDesc := formatSlashCommandMeta(en, "invite")
	if enUsage != en.CmdUsageInvite() || enDesc != en.CmdDescInvite() {
		t.Fatalf("en invite meta = %q %q", enUsage, enDesc)
	}
	zhUsage, zhDesc := formatSlashCommandMeta(zh, "invite")
	if zhUsage != zh.CmdUsageInvite() || zhDesc != zh.CmdDescInvite() {
		t.Fatalf("zh invite meta = %q %q", zhUsage, zhDesc)
	}
}

func TestInviteHistoryFeedback(t *testing.T) {
	res := matrix.CommandResult{FeedbackKind: matrix.CmdFeedbackInvited, FeedbackTarget: "Alice", InviteHistory: matrix.HistoryNoEligibleDevices}
	if got := formatCommandFeedback(locales.In("zh-Hans"), res); got != "已邀请 Alice，但对方没有可接收历史消息的已验证设备" {
		t.Fatal(got)
	}
	res.InviteHistory = matrix.HistoryShareFailed
	if got := formatCommandFeedback(locales.In("en"), res); got != "Invited Alice, but couldn’t share earlier messages" {
		t.Fatal(got)
	}
}
