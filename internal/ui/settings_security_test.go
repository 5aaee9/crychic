// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/secretstore"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

type testCredentialStore map[string]string

func (store testCredentialStore) Get(account string) (string, bool, error) {
	value, found := store[account]
	return value, found, nil
}

func (store testCredentialStore) Set(account, value string) error {
	store[account] = value
	return nil
}

func (store testCredentialStore) Delete(account string) error {
	delete(store, account)
	return nil
}

func TestPrivacySecurityLocalCredentials(t *testing.T) {
	for _, tt := range []struct {
		name     string
		store    secretstore.Store
		status   string
		statusZH string
	}{
		{"system storage", make(testCredentialStore), "Protected by system secure storage", "已由系统安全存储保护"},
		{"no system storage", nil, "Not protected by secure storage", "未使用系统安全存储"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, app := newMutualRoomsUITestApp(t, "")
			a.openSettingsTab("privacy")
			app.Settle()
			app.Find("text:Sign-In Credentials")

			service, err := matrix.NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), a.store, nil, a.NotifyStateChanged, tt.store)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(service.Stop)
			app.Post(func() {
				a.BindMatrix(service)
				a.NotifyStateChanged()
			})
			app.Settle()
			app.Find("text:" + tt.status)

			app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
			app.Settle()
			app.Find("text:" + tt.statusZH)
		})
	}
}

func TestPrivacySecurityKeepsCrossSigningSummary(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.store.WithLock(func(st *state.Store) {
		st.Account.HomeserverURL = "https://matrix.example.org"
	})
	a.openSettingsTab("privacy")
	app.Settle()
	for _, label := range []string{"Homeserver Connection", "Connection Security", "This Device"} {
		if app.Exists(`text:"` + label + `"`) {
			t.Fatalf("%q still shown on Privacy & Security", label)
		}
	}

	app.Post(func() {
		a.store.WithLock(func(st *state.Store) {
			st.Account.HasCrossSigning = true
		})
		a.NotifyStateChanged()
	})
	app.Settle()
	app.Find("text:Cross-signing set up")
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	app.Find("text:已设置交叉签名")
}

func TestMatrixEncryptionDetailsShowsTrustChain(t *testing.T) {
	const master id.Ed25519 = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const selfSigning id.Ed25519 = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
	const device id.Ed25519 = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCA"
	for _, test := range []struct {
		name  string
		width core.Points
	}{
		{"desktop", 1000}, {"compact", 390},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := loggedInStoreForI18nTest()
			store.WithLock(func(st *state.Store) {
				st.Account.TrustChain = state.MatrixTrustChain{
					Loaded: true, MasterKey: master, FirstMasterKey: master, SelfSigningKey: selfSigning, DeviceKey: device,
					SelfSigningSignature: state.SignatureValid, DeviceSignature: state.SignatureMissing,
				}
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), store)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(test.width, 700))
			a.openSettingsTab("privacy")
			app.Settle()
			if test.name == "compact" {
				app.Press(`text:"Privacy & Security"`)
			}
			app.Press(`text:"Matrix Encryption"`)
			app.Settle()
			requireTexts(t, app, "Account Master Key", master.Fingerprint(), "Device Signing Key", "Signature verified", "Signature missing", "This Device’s Key")
			app.Press("label:Copy fingerprint: Account Master Key")
			if app.Clipboard != master.Fingerprint() {
				t.Fatalf("clipboard = %q, want master key fingerprint", app.Clipboard)
			}
			app.Post(func() {
				store.WithLock(func(st *state.Store) {
					st.Account.TrustChain.FirstMasterKey = device
				})
				a.NotifyStateChanged()
			})
			app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
			app.Settle()
			requireTexts(t, app, "Matrix 加密", "账户主密钥已更换", "最初的账户主密钥", "新密钥待此设备签署", "签名有效", "缺少签名")
			app.Press("label:返回")
			app.Settle()
			app.Find("text:登录凭据")
		})
	}
}

func TestPrivacySecurityCompactNavigationAndScrolling(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 700))
	a.openSettingsTab("privacy")
	app.Settle()
	app.Press(`text:"Privacy & Security"`)
	app.Settle()
	app.Find("text:Export Room Keys")
	app.ScrollIntoView("text:Ignored Users")
	app.ScrollIntoView("text:Import Room Keys")
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Path: "/tmp/element-keys.txt", Name: "element-keys.txt"}}
	}
	app.Press("text:Import Room Keys")
	app.Settle()
	app.Find("text:Enter the passphrase for element-keys.txt.")
}

func TestSecurityTabExportRejectsMismatchedPassphrase(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.openSettingsTab("privacy")
	app.Advance(0)

	app.SaveFile = func(nsgotest.FileSave) string {
		t.Fatal("key file saved despite mismatched passphrases")
		return ""
	}
	app.Press("text:Export Room Keys")
	app.Advance(0)
	app.Press(`text:"Export"`)
	app.Find("text:Enter a passphrase")

	app.Type("role:dialog Export Room Keys >> role:textbox >> nth=0", "one")
	app.Type("role:dialog Export Room Keys >> role:textbox >> nth=1", "two")
	app.Press(`text:"Export"`)
	app.Find("text:Passphrases do not match")
}

func TestSecurityTabImportNamesChosenFile(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.openSettingsTab("privacy")
	app.Advance(0)

	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Path: "/tmp/element-keys.txt", Name: "element-keys.txt"}}
	}
	app.Press("text:Import Room Keys")
	app.Advance(0)
	app.Find("text:Enter the passphrase for element-keys.txt.")
	if n := len(app.Query("role:dialog Import Room Keys >> role:textbox")); n != 1 {
		t.Fatalf("import passphrase fields = %d, want 1", n)
	}
}

func TestPrivacyLocalEncryption(t *testing.T) {
	const toggle = "label:Data Encryption"
	t.Run("unavailable", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "")
		svc, err := matrix.NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), a.store, nil, a.NotifyStateChanged, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(svc.Stop)
		a.BindMatrix(svc)
		a.openSettingsTab("privacy")
		app.Settle()
		app.Find("text:Data Encryption")
		app.Find("text:System secure storage is unavailable")
		if !app.Find(toggle).Props.Disabled {
			t.Fatal("switch enabled without secure storage")
		}
	})
	a, mgr, initial, _, app := newMultiAccountTestApp(t)
	a.openSettingsTab("privacy")
	app.Settle()
	app.Find("text:Device Storage")
	app.Find("text:Data Encryption")
	const off = "text:Encrypt stored messages and cache with system secure storage"
	app.Find(off)
	app.ScrollIntoView(toggle)
	app.Press(toggle)
	app.Find("text:Encrypt Stored Data?")
	if mgr.DatabaseEncryptionEnabled() {
		t.Fatal("encrypted before confirmation")
	}
	app.Press("text:Cancel")
	app.Settle()
	if mgr.DatabaseEncryptionEnabled() || app.Find(toggle).Props.Checked || a.localEncryptionAction.Get() != nil {
		t.Fatal("cancel changed encryption or left dialog open")
	}
	previous := initial
	for _, step := range []struct {
		enable                         bool
		title, action, toast, subtitle string
	}{
		{true, "Encrypt Stored Data?", "Encrypt", "Data encryption turned on", "text:Stored messages and cache are encrypted"},
		{false, "Turn Off Data Encryption?", "Turn Off", "Data encryption turned off", off},
	} {
		app.Press(toggle)
		app.Find("text:" + step.title)
		app.Press("text:\"" + step.action + "\"")
		app.WaitFor("text:"+step.toast, 30*time.Second)
		app.Find(step.subtitle)
		if mgr.DatabaseEncryptionEnabled() != step.enable || app.Find(toggle).Props.Checked != step.enable {
			t.Fatalf("expected encryption enabled=%t", step.enable)
		}
		current := mgr.ActiveSession()
		if current == nil || current == previous || current.ID != initial.ID || a.matrix != current.Service || a.store != current.Store || !a.settingsOpen.Get() || a.localEncryptionAction.Get() != nil {
			t.Fatal("session not rebound in settings")
		}
		previous = current
	}
}

func TestPrivacySecurityCredentialStorageDetails(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	secrets := &secretstoretest.Memory{
		Backend: secretstore.BackendInfo{
			Kind:      "freedesktop_secret_service",
			Name:      "GNOME Keyring",
			Detail:    "Login",
			Service:   "crychic.moe",
			Available: true,
		},
	}
	svc, err := matrix.NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), a.store, nil, a.NotifyStateChanged, secrets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	app.Post(func() {
		a.BindMatrix(svc)
		a.NotifyStateChanged()
	})
	a.openSettingsTab("privacy")
	app.WaitFor("text:Protected by GNOME Keyring", 5*time.Second)

	app.Press("text:\"Sign-In Credentials\"")
	app.WaitFor("text:Secure Storage Backend", 5*time.Second)
	requireTexts(t, app, "GNOME Keyring", "Login", "crychic.moe", "Available", "Protected by secure storage")

	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	requireTexts(t, app, "安全存储后端", "GNOME Keyring", "Login", "crychic.moe", "可用", "由系统安全存储保护")

	app.Press("label:返回")
	app.Settle()
	app.Find("text:由 GNOME Keyring 保护")
}

func TestPrivacySecurityDataEncryptionDetails(t *testing.T) {
	a, _, _, _, app := newMultiAccountTestApp(t)
	a.openSettingsTab("privacy")
	app.Settle()
	app.ScrollIntoView("text:\"Data Encryption\"")
	app.Press("text:\"Data Encryption\"")
	app.WaitFor("text:Encryption Parameters", 5*time.Second)
	if a.localEncryptionAction.Get() != nil {
		t.Fatal("opening detail page unexpectedly triggered encryption dialog")
	}
	requireTexts(t, app, "Data encryption is turned off", "Key Custody", "Memory", "Messages & Keys (matrix.db)", "Media & Translation Cache (cache.db)")

	app.Press("label:Back")
	app.Settle()
	app.Press("label:Data Encryption")
	app.Find("text:Encrypt Stored Data?")
	app.Press("text:\"Encrypt\"")
	app.WaitFor("text:Data encryption turned on", 2*time.Minute)

	app.Press("text:\"Data Encryption\"")
	app.WaitFor("text:AES-256-CBC", 5*time.Second)
	app.Find("text:SQLCipher")
	requireTexts(t, app, "AES-256-CBC", "4096 B", "HMAC_SHA512", "HKDF-SHA256", "Messages & Keys (matrix.db)", "Media & Translation Cache (cache.db)")
}

func TestPrivacyPassphraseVaultFlow(t *testing.T) {
	a, mgr, _, _, app := newMultiAccountTestApp(t)
	a.openSettingsTab("privacy")
	app.Settle()

	app.Press(`text:"Sign-In Credentials"`)
	app.WaitFor("text:Set Up Passphrase", 5*time.Second)

	// Enable passphrase with mismatch check first.
	app.Press(`text:"Set Up Passphrase"`)
	app.Find("id:passphrase-new")
	app.Type("id:passphrase-new >> role:textbox", "first-pass")
	app.Type("id:passphrase-confirm >> role:textbox", "other-pass")
	app.Press(`text:"Set Passphrase"`)
	app.Find("text:Passphrases do not match.")

	app.Clear("id:passphrase-confirm >> role:textbox")
	app.Type("id:passphrase-confirm >> role:textbox", "first-pass")
	app.Press(`text:"Set Passphrase"`)
	app.WaitFor("text:Passphrase protection turned on", 30*time.Second)
	if !mgr.PassphraseEnabled() || !mgr.PassphraseUnlocked() {
		t.Fatal("expected passphrase enabled and unlocked")
	}
	app.WaitFor("text:Change Passphrase", 5*time.Second)
	requireTexts(t, app, "Change Passphrase", "Switch to System Storage", "Protected by passphrase")

	// Back on Privacy tab, Data Encryption must work in passphrase mode.
	app.Press("label:Back")
	app.Settle()
	requireTexts(t, app, "Protected by passphrase", "Encrypt stored messages and cache with your passphrase")
	const toggle = "label:Data Encryption"
	if app.Find(toggle).Props.Disabled {
		t.Fatal("data encryption switch disabled in passphrase mode")
	}
	app.Press(toggle)
	app.Find("text:Encrypt Stored Data?")
	app.Find("text:Crychic will encrypt stored messages and cache on this device using your passphrase. Connections will pause briefly during encryption.")
	app.Press(`text:"Encrypt"`)
	app.WaitFor("text:Data encryption turned on", 30*time.Second)

	app.Press(`text:"Data Encryption"`)
	app.WaitFor("text:Key Custody", 5*time.Second)
	requireTexts(t, app, "Passphrase", "Protected by passphrase")
	app.Press("label:Back")
	app.Settle()

	// Change passphrase and switch back to system storage.
	app.Press(`text:"Sign-In Credentials"`)
	app.WaitFor("text:Change Passphrase", 5*time.Second)
	app.Press(`text:"Change Passphrase"`)
	app.Find("id:passphrase-current")
	app.Type("id:passphrase-current >> role:textbox", "wrong-pass")
	app.Type("id:passphrase-new >> role:textbox", "second-pass")
	app.Type("id:passphrase-confirm >> role:textbox", "second-pass")
	app.Press("id:passphrase-submit")
	app.WaitFor("text:Incorrect passphrase.", 10*time.Second)

	app.Clear("id:passphrase-current >> role:textbox")
	app.Type("id:passphrase-current >> role:textbox", "first-pass")
	app.Press("id:passphrase-submit")
	app.WaitFor("text:Passphrase updated", 30*time.Second)

	app.Press(`text:"Switch to System Storage"`)
	app.Find("id:passphrase-current")
	app.Type("id:passphrase-current >> role:textbox", "first-pass")
	app.Press(`text:"Switch Back"`)
	app.WaitFor("text:Incorrect passphrase.", 10*time.Second)

	app.Clear("id:passphrase-current >> role:textbox")
	app.Type("id:passphrase-current >> role:textbox", "second-pass")
	app.Press(`text:"Switch Back"`)
	app.WaitFor("text:Switched back to system secure storage", 30*time.Second)
	if mgr.PassphraseEnabled() {
		t.Fatal("passphrase still enabled after switching back")
	}
}
