// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"os"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/custody"
	"crychic/internal/keywrap"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"crychic/internal/theme"
)

// roomKeysAction is the open room key dialog: an export, or an import of
// File.
type roomKeysAction struct {
	Import bool
	File   core.File
}

const roomKeysFileName = "crychic-keys.txt"

type accountTrustLevel uint8

const (
	accountTrustOK accountTrustLevel = iota
	accountTrustUnverified
	accountTrustKeyChanged
)

func accountEncryptionTrust(account state.AccountState) accountTrustLevel {
	if account.IsGuest {
		return accountTrustOK
	}
	chain := account.TrustChain
	switch {
	case chain.MasterKeyChanged() && chain.MasterKeyDeviceSignature != state.SignatureValid:
		return accountTrustKeyChanged
	case chain.Loaded && chain.DeviceTrust() == id.TrustStateUnset:
		return accountTrustUnverified
	case account.VerificationChecked && !account.HasCrossSigning && chain.MasterKey == "":
		return accountTrustUnverified
	case account.VerificationChecked && !account.Verified:
		return accountTrustUnverified
	default:
		return accountTrustOK
	}
}

func (s *settingsState) securityStatusGroup(cx *core.Scope) core.Node {
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupStatus(cx) }, nil,
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityMatrixEncryption(cx) }, func() string {
			account := s.accountSnapshot()
			chain := account.TrustChain
			switch {
			case chain.MasterKeyChanged() && chain.MasterKeyDeviceSignature != state.SignatureValid:
				return locales.SettingsSecurityMasterKeyChanged(cx)
			case chain.MasterKey != "" || account.HasCrossSigning:
				return locales.SettingsSecurityCrossSigningSetUp(cx)
			case account.VerificationChecked:
				return locales.SettingsSecurityCrossSigningNotSetUp(cx)
			default:
				return locales.SettingsSecurityPending(cx)
			}
		}, adwRowTrailingIcon(core.Icon{
			SVG:   lucide.ChevronRight(),
			Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
		}), func() { s.matrixEncryptionOpen.Set(true) }),
	)
}

func (a *App) localCredentialProtection() custody.LocalCredentialProtection {
	if a.accounts != nil {
		return a.accounts.LocalCredentialProtection()
	}
	if a.matrix != nil {
		return a.matrix.LocalCredentialProtection()
	}
	return custody.LocalCredentialProtectionUnknown
}

func supportsLocalEncryption(p custody.LocalCredentialProtection) bool {
	return p == custody.LocalCredentialProtectionSystemStorage || p == custody.LocalCredentialProtectionPassphrase
}

func (a *App) localEncryptionEnabled() bool {
	return a.accounts != nil && a.accounts.DatabaseEncryptionEnabled()
}

func (a *App) hasLockedAccounts() bool { return a.accounts != nil && a.accounts.HasLockedAccounts() }

func (a *App) isMigratingEncryption() bool { return a.accounts != nil && a.accounts.IsMigrating() }

func (s *settingsState) localProtectionGroup(cx *core.Scope) core.Node {
	a := s.app
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupDevice(cx) }, nil,
		a.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityLocalCredentials(cx) }, func() string {
			a.observeService()
			_ = a.accountRev.Get()
			switch a.localCredentialProtection() {
			case custody.LocalCredentialProtectionPassphrase:
				return locales.SettingsSecurityLocalCredentialsPassphrase(cx)
			case custody.LocalCredentialProtectionSystemStorage:
				if s.localSecurity != nil {
					if d := s.localSecurity.details.Get(); d != nil && d.Backend.Name != "" {
						return locales.SettingsSecurityLocalCredentialsProtectedBy(cx, d.Backend.Name)
					}
				}
				return locales.SettingsSecurityLocalCredentialsProtected(cx)
			case custody.LocalCredentialProtectionDisabled:
				return locales.SettingsSecurityLocalCredentialsDisabled(cx)
			default:
				return locales.SettingsSecurityPending(cx)
			}
		}, adwRowTrailingIcon(core.Icon{
			SVG:   lucide.ChevronRight(),
			Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
		}), func() { s.pushSubpage(subpageCredentialStorage) }),
		s.localEncryptionRow(cx),
	)
}

type localEncryptionAction struct{ Enable bool }

func (s *settingsState) localEncryptionRow(cx *core.Scope) core.Node {
	a := s.app
	checked := func() bool {
		a.observeService()
		_ = a.accountRev.Get()
		return a.localEncryptionEnabled()
	}
	return a.adwSwitchDetailRow(cx, func() string { return locales.SettingsSecurityLocalEncryption(cx) }, func() string {
		enabled := checked()
		protection := a.localCredentialProtection()
		switch {
		case protection == custody.LocalCredentialProtectionUnknown && a.accounts == nil && a.matrix == nil:
			return locales.SettingsSecurityPending(cx)
		case !enabled && !supportsLocalEncryption(protection):
			return locales.SettingsSecurityLocalEncryptionUnavailable(cx)
		case a.hasLockedAccounts():
			return locales.SettingsSecurityLocalEncryptionLocked(cx)
		case enabled:
			return locales.SettingsSecurityLocalEncryptionOn(cx)
		case protection == custody.LocalCredentialProtectionPassphrase:
			return locales.SettingsSecurityLocalEncryptionOffPassphrase(cx)
		default:
			return locales.SettingsSecurityLocalEncryptionOff(cx)
		}
	}, checked, func() bool {
		unavailable := !checked() && !supportsLocalEncryption(a.localCredentialProtection())
		return unavailable || a.hasLockedAccounts() || a.accounts == nil || a.isMigratingEncryption()
	}, func(enable bool) { a.openLocalEncryptionDialog(localEncryptionAction{Enable: enable}) }, func() { s.pushSubpage(subpageDataEncryption) })
}

func (a *App) openLocalEncryptionDialog(initial localEncryptionAction) {
	presentActionPopup(a, "local-encryption", initial, func(ctl *actionPopupCtl[localEncryptionAction]) actionPopupSpec {
		cx := ctl.Cx
		enabling := func() bool { return ctl.Target().Enable }
		inCall := func() bool { return a.activeCall != nil && a.activeCall.Get().Active() }
		disabled := func() bool { return ctl.Busy.Get() || inCall() }
		textStyle := func() core.Style {
			return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
		}
		status := core.View{Style: core.Style{MinHeight: core.Pt(uiPt(40)), JustifyContent: core.JustifyCenter}, Children: []core.Node{
			core.Show{When: ctl.Busy.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)}, Children: []core.Node{
					nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
					core.Text{ContentFunc: func() string {
						if enabling() {
							return locales.SettingsSecurityLocalEncryptionEnabling(cx)
						}
						return locales.SettingsSecurityLocalEncryptionDisabling(cx)
					}, StyleFunc: textStyle},
				}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: inCall, Then: func(cx *core.Scope) core.Node {
					return a.inlineError(core.NewSignal(cx, locales.SettingsSecurityLocalEncryptionInCall(cx)))
				}, Else: func(*core.Scope) core.Node { return a.inlineError(ctl.ErrText) }}
			}},
		}}
		return actionPopupSpec{
			Title: func() string {
				if enabling() {
					return locales.SettingsSecurityLocalEncryptionEnableTitle(cx)
				}
				return locales.SettingsSecurityLocalEncryptionDisableTitle(cx)
			},
			Padding:  core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)},
			Gap:      uiPt(12),
			OwnError: true,
			Body: []core.Node{
				core.Text{ContentFunc: func() string {
					if enabling() {
						if a.localCredentialProtection() == custody.LocalCredentialProtectionPassphrase {
							return locales.SettingsSecurityLocalEncryptionEnableDescPassphrase(cx)
						}
						return locales.SettingsSecurityLocalEncryptionEnableDesc(cx)
					}
					return locales.SettingsSecurityLocalEncryptionDisableDesc(cx)
				}, StyleFunc: textStyle},
				status,
			},
			Footer: []core.Node{
				a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, ctl.Busy.Get, ctl.Dismiss),
				a.adwCompactButtonToggle(cx, func() string {
					if enabling() {
						return locales.SettingsSecurityLocalEncryptionEnableAction(cx)
					}
					return locales.SettingsSecurityLocalEncryptionDisableAction(cx)
				}, enabling, adwButtonSuggested, adwButtonRegular, disabled, ctl.Busy.Get, ctl.Submit),
			},
			Prepare: func() (func(context.Context) error, func()) {
				if inCall() {
					return nil, nil
				}
				enable, mgr := enabling(), a.accounts
				return func(ctx context.Context) error { return mgr.SetDatabaseEncryption(ctx, enable) }, func() {
					if enable {
						a.showToast(locales.SettingsSecurityLocalEncryptionEnabledToast(cx))
					} else {
						a.showToast(locales.SettingsSecurityLocalEncryptionDisabledToast(cx))
					}
				}
			},
			OnError: func(err error) bool {
				switch {
				case errors.Is(err, custody.ErrDatabaseEncryptionSpace):
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionErrSpace(cx))
				case errors.Is(err, custody.ErrDatabaseEncryptionUnavailable):
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionErrStorage(cx))
				case errors.Is(err, matrix.ErrLockedAccountsPresent):
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionLocked(cx))
				default:
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionErrGeneric(cx))
				}
				return true
			},
		}
	})
}

type passphraseVaultActionKind int

const (
	passphraseActionEnable passphraseVaultActionKind = iota + 1
	passphraseActionChange
	passphraseActionDisable
)

func (a *App) openPassphraseVaultDialog(initial passphraseVaultActionKind) {
	if initial == 0 {
		return
	}
	presentActionPopup(a, "passphrase-vault", initial, func(ctl *actionPopupCtl[passphraseVaultActionKind]) actionPopupSpec {
		cx := ctl.Cx
		current := core.NewSignal(cx, "")
		pass := core.NewSignal(cx, "")
		confirm := core.NewSignal(cx, "")

		inCallBlocked := func() bool {
			return ctl.Target() != passphraseActionChange && a.activeCall != nil && a.activeCall.Get().Active()
		}
		disabled := func() bool { return ctl.Busy.Get() || inCallBlocked() }
		textStyle := func() core.Style {
			return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
		}
		status := core.View{Style: core.Style{MinHeight: core.Pt(uiPt(36)), JustifyContent: core.JustifyCenter}, Children: []core.Node{
			core.Show{When: ctl.Busy.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)}, Children: []core.Node{
					nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
					core.Text{ContentFunc: func() string {
						switch ctl.Target() {
						case passphraseActionChange:
							return locales.SettingsSecurityPassphraseChanging(cx)
						case passphraseActionDisable:
							return locales.SettingsSecurityPassphraseDisabling(cx)
						default:
							return locales.SettingsSecurityPassphraseSettingUp(cx)
						}
					}, StyleFunc: textStyle},
				}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: inCallBlocked, Then: func(cx *core.Scope) core.Node {
					return a.inlineError(core.NewSignal(cx, locales.SettingsSecurityPassphraseInCall(cx)))
				}, Else: func(*core.Scope) core.Node { return a.inlineError(ctl.ErrText) }}
			}},
		}}

		return actionPopupSpec{
			Title: func() string {
				switch ctl.Target() {
				case passphraseActionChange:
					return locales.SettingsSecurityPassphraseChangeTitle(cx)
				case passphraseActionDisable:
					return locales.SettingsSecurityPassphraseDisableTitle(cx)
				default:
					return locales.SettingsSecurityPassphraseSetupTitle(cx)
				}
			},
			Width:    uiPt(420),
			Padding:  core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)},
			Gap:      uiPt(12),
			OwnError: true,
			Body: []core.Node{
				core.Text{ContentFunc: func() string {
					switch ctl.Target() {
					case passphraseActionChange:
						return locales.SettingsSecurityPassphraseChangeDesc(cx)
					case passphraseActionDisable:
						return locales.SettingsSecurityPassphraseDisableDesc(cx)
					default:
						return locales.SettingsSecurityPassphraseSetupDesc(cx)
					}
				}, StyleFunc: textStyle},
				core.Dynamic(func(cx *core.Scope) core.Node {
					var fields []core.Node
					switch ctl.Target() {
					case passphraseActionEnable:
						fields = []core.Node{
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseField(cx) }, nil, pass, true, ctl.Submit), "passphrase-new"),
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseConfirm(cx) }, nil, confirm, true, ctl.Submit), "passphrase-confirm"),
						}
					case passphraseActionChange:
						fields = []core.Node{
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseCurrent(cx) }, nil, current, true, ctl.Submit), "passphrase-current"),
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseNew(cx) }, nil, pass, true, ctl.Submit), "passphrase-new"),
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseConfirm(cx) }, nil, confirm, true, ctl.Submit), "passphrase-confirm"),
						}
					case passphraseActionDisable:
						fields = []core.Node{
							withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseCurrent(cx) }, nil, current, true, ctl.Submit), "passphrase-current"),
						}
					default:
						return core.Group{}
					}
					return a.adwBoxedList(cx, fields...)
				}),
				status,
			},
			Footer: []core.Node{
				a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, ctl.Busy.Get, ctl.Dismiss),
				withTestID(a.adwCompactButtonToggle(cx, func() string {
					switch ctl.Target() {
					case passphraseActionDisable:
						return locales.SettingsSecurityPassphraseDisableAction(cx)
					case passphraseActionChange:
						return locales.SettingsSecurityPassphraseChangeAction(cx)
					default:
						return locales.SettingsSecurityPassphraseSetupAction(cx)
					}
				}, func() bool { return ctl.Target() == passphraseActionDisable }, adwButtonRegular, adwButtonSuggested, disabled, ctl.Busy.Get, ctl.Submit), "passphrase-submit"),
			},
			Prepare: func() (func(context.Context) error, func()) {
				k, mgr := ctl.Target(), a.accounts
				if k == 0 || inCallBlocked() || mgr == nil {
					return nil, nil
				}
				cur, next, conf := current.Get(), pass.Get(), confirm.Get()
				switch k {
				case passphraseActionEnable:
					if next == "" {
						ctl.ErrText.Set(locales.SettingsSecurityPassphraseEmpty(cx))
						return nil, nil
					}
					if next != conf {
						ctl.ErrText.Set(locales.SettingsSecurityPassphraseMismatch(cx))
						return nil, nil
					}
				case passphraseActionChange:
					if cur == "" || next == "" {
						ctl.ErrText.Set(locales.SettingsSecurityPassphraseEmpty(cx))
						return nil, nil
					}
					if next != conf {
						ctl.ErrText.Set(locales.SettingsSecurityPassphraseMismatch(cx))
						return nil, nil
					}
				case passphraseActionDisable:
					if cur == "" {
						ctl.ErrText.Set(locales.SettingsSecurityPassphraseEmpty(cx))
						return nil, nil
					}
				}
				return func(ctx context.Context) error {
						switch k {
						case passphraseActionEnable:
							return mgr.EnablePassphrase(ctx, next)
						case passphraseActionChange:
							return mgr.ChangePassphrase(ctx, cur, next)
						default:
							return mgr.DisablePassphrase(ctx, cur)
						}
					}, func() {
						switch k {
						case passphraseActionEnable:
							a.showToast(locales.SettingsSecurityPassphraseEnabledToast(cx))
						case passphraseActionChange:
							a.showToast(locales.SettingsSecurityPassphraseChangedToast(cx))
						case passphraseActionDisable:
							a.showToast(locales.SettingsSecurityPassphraseDisabledToast(cx))
						}
					}
			},
			OnError: func(err error) bool {
				switch {
				case errors.Is(err, keywrap.ErrWrongPassphrase):
					ctl.ErrText.Set(locales.SettingsSecurityPassphraseWrong(cx))
				case errors.Is(err, custody.ErrDatabaseEncryptionUnavailable):
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionErrStorage(cx))
				case errors.Is(err, matrix.ErrLockedAccountsPresent):
					ctl.ErrText.Set(locales.SettingsSecurityLocalEncryptionLocked(cx))
				default:
					ctl.ErrText.Set(locales.SettingsSecurityPassphraseErrGeneric(cx))
				}
				return true
			},
		}
	})
}

func (s *settingsState) roomKeysGroup(cx *core.Scope) core.Node {
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG:   lucide.ChevronRight(),
			Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSubtle},
		})
	}
	return s.app.adwPreferencesGroupFunc(cx,
		func() string { return locales.SettingsSecurityGroupRoomKeys(cx) },
		func() string { return locales.SettingsSecurityRoomKeysDesc(cx) },
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityExportKeys(cx) }, nil, chevron(), func() {
			s.app.openRoomKeysDialog(roomKeysAction{})
		}),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityImportKeys(cx) }, nil, chevron(), s.pickRoomKeyFile),
	)
}

func (s *settingsState) pickRoomKeyFile() {
	s.cx.PickFiles(core.PickFilesOptions{
		Title:  locales.SettingsSecurityChooseKeyFile(s.cx),
		Button: locales.CommonSelect(s.cx),
	}, func(files []core.File, err error) {
		if err != nil || len(files) == 0 || files[0].Path == "" {
			return
		}
		s.app.openRoomKeysDialog(roomKeysAction{Import: true, File: files[0]})
	})
}

func (a *App) openRoomKeysDialog(initial roomKeysAction) {
	presentPopup(a, "room-keys", initial, func(cx *core.Scope, current func() roomKeysAction, dismiss func()) adwPopupSpec {
		pass := core.NewSignal(cx, "")
		confirm := core.NewSignal(cx, "")
		busy := core.NewSignal(cx, false)
		errMsg := core.NewSignal(cx, "")

		isImport := func() bool { return current().Import }
		// The native picker can outlive the popup's closing transition. Dispose
		// its owner on dismissal so a late result cannot close a reopened popup.
		var request *core.Scope
		endRequest := func() {
			if request != nil {
				request.Dispose()
				request = nil
			}
		}
		closeDialog := func() {
			endRequest()
			busy.Set(false)
			dismiss()
		}
		saveKeys := func(owner *core.Scope, data []byte, sameAccount func() bool) {
			busy.Set(true)
			opts := core.SaveOptions{Name: roomKeysFileName, MIME: "text/plain", Data: data}
			owner.SaveFile(opts, func(saved bool, path string, err error) {
				if owner.Disposed() {
					return
				}
				busy.Set(false)
				if !sameAccount() {
					return
				}
				switch {
				case err != nil:
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
				case saved:
					closeDialog()
					a.showToast(locales.DlSavedToast(cx, savedToastName(path, roomKeysFileName)))
				}
			})
		}

		type keyResult struct {
			data            []byte
			imported, total int
		}
		submit := func() {
			t := current()
			if busy.Get() {
				return
			}
			p := pass.Get()
			switch {
			case p == "":
				errMsg.Set(locales.RoomKeysPassphraseEmpty(cx))
				return
			case !t.Import && p != confirm.Get():
				errMsg.Set(locales.RoomKeysPassphraseMismatch(cx))
				return
			}
			svc := a.matrix
			if svc == nil {
				return
			}
			keys := svc.Trust()
			if keys == nil {
				return
			}
			endRequest()
			owner := newOpScope(cx)
			if owner == nil {
				return
			}
			request = owner
			sameAccount := a.sameMatrix(svc)
			errMsg.Set("")
			runScopedOpResult(owner, scopedOpResultOptions[keyResult]{
				Busy:            busy,
				CancelOnDispose: !t.Import,
				Guard:           sameAccount,
				Work: func(ctx context.Context) (keyResult, error) {
					if !t.Import {
						data, err := keys.ExportRoomKeys(ctx, p)
						return keyResult{data: data}, err
					}
					data, err := os.ReadFile(t.File.Path)
					if err != nil {
						return keyResult{}, err
					}
					imported, total, err := keys.ImportRoomKeys(ctx, p, data)
					return keyResult{imported: imported, total: total}, err
				},
				OnDone: func(result keyResult, err error) {
					if err != nil {
						errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					if t.Import {
						closeDialog()
						a.showToast(locales.RoomKeysImported(cx, strconv.Itoa(result.imported), result.total))
						return
					}
					saveKeys(owner, result.data, sameAccount)
				},
			})
		}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string {
				if isImport() {
					return locales.SettingsSecurityImportKeys(cx)
				}
				return locales.SettingsSecurityExportKeys(cx)
			},
			Width: uiPt(400),
			Body: []core.Node{
				core.View{
					Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								t := current()
								if t.Import {
									return locales.RoomKeysImportDesc(cx, t.File.Name)
								}
								return locales.RoomKeysExportDesc(cx)
							},
							Style: core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: theme.ColorTextSecondary},
						},
						a.adwBoxedList(cx,
							a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysPassphrase(cx) }, nil, pass, true, submit),
							core.Show{
								When: func() bool { return !isImport() },
								Then: func(cx *core.Scope) core.Node {
									return a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysConfirmPassphrase(cx) }, nil, confirm, true, submit)
								},
							},
						),
						a.inlineError(errMsg),
					},
				},
			},
			Footer: []core.Node{
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				a.adwCompactButtonBusy(cx, func() string {
					if isImport() {
						return locales.RoomKeysImport(cx)
					}
					return locales.RoomKeysExport(cx)
				}, adwButtonSuggested, nil, busy.Get, submit),
			},
		}
	})
}
