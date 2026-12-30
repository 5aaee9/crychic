// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"crychic/internal/matrix/trust"
	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

func startUnverified(t *testing.T, size nsgotest.Option, edit func(s *state.Store)) *nsgotest.App {
	t.Helper()
	_, app := startUnverifiedApp(t, size, edit, nil)
	return app
}

func startUnverifiedApp(t *testing.T, size nsgotest.Option, edit func(s *state.Store), setup func(a *App)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Account.VerificationChecked = true
		s.Account.HasCrossSigning = true
		s.Account.HasSSSS = true
		if edit != nil {
			edit(s)
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	if setup != nil {
		setup(a)
	}
	return a, nsgotest.Start(t, a.Root, size)
}

func TestVerifyDeviceChooser(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), nil)
	if app.Exists("text:Skip for Now") {
		t.Fatal("skip button must be gone: skipping leaves the device without rooms")
	}
	if app.Exists("label:Back") {
		t.Fatal("chooser has nothing to go back to")
	}

	app.Press("text:Use Recovery Key")
	app.Find("text:Enter Recovery Key")
	app.Press("label:Back")
	app.Find("text:Use Another Device")
}

func TestVerifyDeviceHidesRecoveryKeyWithoutSecretStorage(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasSSSS = false })
	app.Find("text:Use Another Device")
	if app.Exists("text:Use Recovery Key") {
		t.Fatal("recovery key option shown for an account without secret storage")
	}
}

// recoveryKeyPattern matches a recovery key shown as two lines of six groups
// of four base58 characters.
var recoveryKeyPattern = regexp.MustCompile(`^(([1-9A-HJ-NP-Za-km-z]{4} ){5}[1-9A-HJ-NP-Za-km-z]{4}\n)([1-9A-HJ-NP-Za-km-z]{4} ){5}[1-9A-HJ-NP-Za-km-z]{4}$`)

func TestVerifyDeviceSetsUpEncryption(t *testing.T) {
	var calls []*uia.Auth
	var resets []*trust.EncryptionReset
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasCrossSigning = false }, func(a *App) {
		a.resetEncryptionFn = func(_ context.Context, r *trust.EncryptionReset, auth *uia.Auth) error {
			calls = append(calls, auth)
			resets = append(resets, r)
			if auth == nil || auth.Password != "pw" {
				return &uia.RequiredError{Session: "S", PasswordFlow: true, Rejected: auth != nil}
			}
			return nil
		}
	})
	app.Find("text:Set Up Encryption")
	app.Find("text:Log Out")
	app.Press("id:recovery-begin")
	app.Settle()
	requireTexts(t, app, "Save Your Recovery Key")
	app.Find("id:recovery-key")
	key := ""
	for _, text := range app.Texts() {
		if recoveryKeyPattern.MatchString(text) {
			key = strings.ReplaceAll(text, "\n", " ")
		}
	}
	if key == "" {
		t.Fatalf("no recovery key in %v", app.Texts())
	}

	app.Press("id:recovery-continue")
	waitUntil(t, app, "password asked", func() bool { return slices.Contains(app.Texts(), "Password") })
	requireTexts(t, app, "Confirm It's You")
	app.Type("role:textbox", "pw")
	app.Press("id:recovery-continue")
	waitUntil(t, app, "reset applied", func() bool { return len(calls) == 2 })
	if calls[0] != nil || calls[1].Session != "S" || calls[1].Password != "pw" {
		t.Fatalf("auth = %+v", calls)
	}
	if resets[0] != resets[1] || resets[1].Key.String() != key {
		t.Fatal("retry must apply the reset whose key the user saved")
	}
}

func TestVerifyDeviceResetAsksInBrowser(t *testing.T) {
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), nil, func(a *App) {
		a.resetEncryptionFn = func(context.Context, *trust.EncryptionReset, *uia.Auth) error {
			return &uia.RequiredError{Session: "S", NextStage: uia.AuthTypeOAuth, ApprovalURL: "https://auth.example.org/account"}
		}
	})
	app.Press("text:Reset Encryption")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?")
	app.Press("id:recovery-begin")
	app.Settle()
	app.Press("id:recovery-continue")
	waitUntil(t, app, "browser asked", func() bool { return slices.Contains(app.Texts(), "Confirm in Browser") })
}

func TestVerifyDeviceBackReturnsToChooser(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(480, 720), nil)
	for _, option := range []string{"Use Recovery Key", "Reset Encryption"} {
		app.Press("text:" + option)
		app.Settle()
		app.Back()
		app.Settle()
		app.Find("text:Use Another Device")
	}
	if app.BackUnhandled != 0 || app.Exists("id:login-back-button") {
		t.Fatal("verification steps and the chooser disagree about back")
	}
}

func TestVerifyDeviceResetCancel(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), nil)
	app.Press("text:Reset Encryption")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?")
	app.Press("text:Cancel")
	app.Settle()
	app.Find("text:Use Another Device")
}

func TestVerifyDeviceResetShowsErrors(t *testing.T) {
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), nil, func(a *App) {
		a.resetEncryptionFn = func(context.Context, *trust.EncryptionReset, *uia.Auth) error {
			return mxerr.ErrClientUnavailable
		}
	})
	app.Press("text:Reset Encryption")
	app.Settle()
	app.Press("id:recovery-begin")
	app.Settle()
	app.Press("id:recovery-continue")
	waitUntil(t, app, "failure shown", func() bool { return slices.Contains(app.Texts(), "Try Again") })
	requireTexts(t, app, "Client unavailable")
}

func TestVerifyDeviceCompareEmojiFitsNarrowWindow(t *testing.T) {
	const width = 360
	app := startUnverified(t, nsgotest.Size(width, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationCompare,
			DeviceName: "Phone",
			Emojis: sasEmojis("🐶", "Dog", "🐱", "Cat", "🦁", "Lion", "🐎", "Horse",
				"🦄", "Unicorn", "🐷", "Pig", "🎧", "Headphones"),
		}
	})
	for _, name := range []string{"Dog", "Headphones"} {
		f := app.Find("text:" + name).Frame
		if f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
			t.Fatalf("%s overflows the %dpt window: %+v", name, width, f)
		}
	}
}

func sasEmojis(pairs ...string) []state.SASEmoji {
	out := make([]state.SASEmoji, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, state.SASEmoji{Emoji: pairs[i], Description: pairs[i+1]})
	}
	return out
}

func TestVerificationDialogInWorkspace(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationIncoming,
			Incoming:   true,
			DeviceName: "New Laptop",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 640))
	app.Find("text:Verification Request")

	st.WithLock(func(s *state.Store) { s.Verification = state.Verification{} })
	a.NotifyStateChanged()
	app.Settle()
	app.WaitForGone("text:Verification Request", time.Second)
}

func TestVerifyDeviceShowsQRCode(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(360, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:          "txn",
			Phase:          state.VerificationShowQR,
			DeviceName:     "Phone",
			QRCode:         []byte("MATRIX\x02\x02\x00\x03txn0123456789abcdef"),
			EmojiAvailable: true,
		}
	})
	app.Find("text:Scan this code with Phone.")
	code := app.Find("label:Verification code").Frame
	if code.Size.Width <= 0 || code.Origin.X < 0 || code.Origin.X+code.Size.Width > 360 {
		t.Fatalf("QR code does not fit the window: %+v", code)
	}
	app.Find("text:Compare Emoji Instead")
}

func TestVerifyUserDialogNamesTheUser(t *testing.T) {
	const bob = "@bob:example.org"
	for name, tc := range map[string]struct {
		v    state.Verification
		want []string
	}{
		"incoming": {state.Verification{Phase: state.VerificationIncoming, Incoming: true}, []string{bob + " wants to verify you. You will both compare the same emoji.", "Accept", "Decline"}},
		"waiting":  {state.Verification{Phase: state.VerificationWaiting}, []string{"Waiting for " + bob, "They can accept in your direct chat."}},
		"compare": {
			state.Verification{Phase: state.VerificationCompare, DeviceID: "PHONE", Emojis: []state.SASEmoji{{Emoji: "🐶", Description: "Dog"}}},
			[]string{"Ask " + bob + " in person or on a call if they see the same emoji in the same order.", "Dog", "They Match"},
		},
		"verified": {state.Verification{Phase: state.VerificationVerified}, []string{"User Verified", "You confirmed the encryption identity of " + bob + "."}},
		"device only": {
			state.Verification{Phase: state.VerificationCancelled, CancelKind: state.VerifyCancelNoIdentity},
			[]string{"The other app did not confirm an encryption identity, so the user is still unverified."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.v.TxnID, tc.v.UserID, tc.v.RoomID = "$request", bob, "!dm:example.org"
			app := startUnverified(t, nsgotest.Size(900, 640), func(s *state.Store) {
				s.Account.Verified = true
				s.Verification = tc.v
			})
			app.Settle()
			requireTexts(t, app, append(tc.want, "User Verification")...)
		})
	}
}

func TestVerificationRequestStaysOutOfStatusGroups(t *testing.T) {
	now := time.Now()
	raw := make([]*state.Message, 0, 2*chatStatusGroupThreshold+3)
	for i := range 2*chatStatusGroupThreshold + 3 {
		m := &state.Message{EventID: id.EventID(fmt.Sprintf("$%d", i)), Sender: "@alice:example.org", Timestamp: now.Add(time.Duration(i) * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined}
		if i == chatStatusGroupThreshold+1 {
			m.EventID, m.StatusKind, m.StatusTarget = "$request", state.StatusVerificationRequest, "@me:example.org"
		}
		raw = append(raw, m)
	}
	rows := buildChatTimelineModel(chatTimelineSource{RoomID: "!r:example.org", Raw: raw}).Rows
	if !slices.ContainsFunc(rows, func(r chatRow) bool { return r.Kind == chatRowStatus && r.Msg != nil && r.Msg.EventID == "$request" }) {
		t.Fatalf("verification request has no row of its own in %d rows", len(rows))
	}
}

func TestVerifyDeviceScansTheirCode(t *testing.T) {
	a, app := startUnverifiedApp(t, nsgotest.Size(360, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:          "txn",
			Phase:          state.VerificationScanQR,
			DeviceName:     "Phone",
			ScanAvailable:  true,
			EmojiAvailable: true,
		}
	}, nil)
	app.SetEnvironment(core.Environment{ScanCode: true})
	app.ScanCode = func(nsgotest.CodeScan) (*core.ScannedCode, error) {
		return &core.ScannedCode{Kind: core.CodeQR, Bytes: []byte("MATRIX\x02\x01")}, nil
	}
	app.Settle()
	requireTexts(t, app, "Scan Their Code", "Scan the code that Phone shows.", "Compare Emoji Instead")
	app.Press("text:Scan Code")
	app.Settle()
	if len(app.Scans) != 1 {
		t.Fatalf("scans = %d, want 1", len(app.Scans))
	}
	if a.hasModal("scanned-text") {
		t.Fatal("a verification code should not show as scanned text")
	}
}

func TestVerifyDeviceOffersScanningOnlyWithAScanner(t *testing.T) {
	v := state.Verification{TxnID: "txn", Phase: state.VerificationShowQR, DeviceName: "Phone", QRCode: []byte("MATRIX\x02\x02\x00\x03txn0123456789abcdef"), ScanAvailable: true}
	app := startUnverified(t, nsgotest.Size(360, 720), func(s *state.Store) { s.Verification = v })
	app.Find("text:Scan this code with Phone.")
	if app.Exists("text:Scan Their Code") {
		t.Fatal("a device without a scanner offers to scan their code")
	}
	app.SetEnvironment(core.Environment{ScanCode: true})
	app.Settle()
	app.Find("text:Scan Their Code")
}

func TestVerifyDeviceWaitsForTheScanToBeConfirmed(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(360, 720), func(s *state.Store) {
		s.Verification = state.Verification{TxnID: "txn", Phase: state.VerificationScanned, DeviceName: "Phone"}
	})
	requireTexts(t, app, "Confirm the scan on Phone too.", "Cancel")
}
