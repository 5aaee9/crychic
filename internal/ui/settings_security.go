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
	presentPopup(a, "local-encryption", initial, func(cx *core.Scope, current func() localEncryptionAction, dismiss func()) adwPopupSpec {
		busy := core.NewSignal(cx, false)
		errMsg := core.NewSignal(cx, "")
		enabling := func() bool { return current().Enable }
		inCall := func() bool { return a.activeCall != nil && a.activeCall.Get().Active() }
		disabled := func() bool { return busy.Get() || inCall() }
		closeDialog := func() {
			if !busy.Get() {
				dismiss()
			}
		}
		submit := func() {
			if disabled() {
				return
			}
			enable := enabling()
			mgr := a.accounts
			busy.Set(true)
			errMsg.Set("")
			go func() {
				err := mgr.SetDatabaseEncryption(context.Background(), enable)
				cx.Post(func() {
					busy.Set(false)
					switch {
					case err == nil:
						closeDialog()
						if enable {
							a.showToast(locales.SettingsSecurityLocalEncryptionEnabledToast(cx))
						} else {
							a.showToast(locales.SettingsSecurityLocalEncryptionDisabledToast(cx))
						}
					case errors.Is(err, custody.ErrDatabaseEncryptionSpace):
						errMsg.Set(locales.SettingsSecurityLocalEncryptionErrSpace(cx))
					case errors.Is(err, custody.ErrDatabaseEncryptionUnavailable):
						errMsg.Set(locales.SettingsSecurityLocalEncryptionErrStorage(cx))
					case errors.Is(err, matrix.ErrLockedAccountsPresent):
						errMsg.Set(locales.SettingsSecurityLocalEncryptionLocked(cx))
					default:
						errMsg.Set(locales.SettingsSecurityLocalEncryptionErrGeneric(cx))
					}
				})
			}()
		}
		textStyle := func() core.Style {
			return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
		}
		status := core.View{Style: core.Style{MinHeight: core.Pt(uiPt(40)), JustifyContent: core.JustifyCenter}, Children: []core.Node{
			core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node {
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
				}, Else: func(*core.Scope) core.Node { return a.inlineError(errMsg) }}
			}},
		}}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string {
				if enabling() {
					return locales.SettingsSecurityLocalEncryptionEnableTitle(cx)
				}
				return locales.SettingsSecurityLocalEncryptionDisableTitle(cx)
			},
			Width: uiPt(400),
			Body: []core.Node{core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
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
				}}},
			Footer: []core.Node{
				a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, busy.Get, closeDialog),
				core.Show{When: enabling, Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButtonBusy(cx, func() string { return locales.SettingsSecurityLocalEncryptionEnableAction(cx) }, adwButtonSuggested, disabled, busy.Get, submit)
				}, Else: func(cx *core.Scope) core.Node {
					return a.adwCompactButtonBusy(cx, func() string { return locales.SettingsSecurityLocalEncryptionDisableAction(cx) }, adwButtonRegular, disabled, busy.Get, submit)
				}},
			}}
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
	presentPopup(a, "passphrase-vault", initial, func(cx *core.Scope, kind func() passphraseVaultActionKind, dismiss func()) adwPopupSpec {
		current := core.NewSignal(cx, "")
		pass := core.NewSignal(cx, "")
		confirm := core.NewSignal(cx, "")
		busy := core.NewSignal(cx, false)
		errMsg := core.NewSignal(cx, "")

		inCallBlocked := func() bool {
			return kind() != passphraseActionChange && a.activeCall != nil && a.activeCall.Get().Active()
		}
		disabled := func() bool { return busy.Get() || inCallBlocked() }
		closeDialog := func() {
			if busy.Get() {
				return
			}
			dismiss()
		}
		submit := func() {
			k := kind()
			if k == 0 || disabled() {
				return
			}
			mgr := a.accounts
			if mgr == nil {
				return
			}
			cur, next, conf := current.Get(), pass.Get(), confirm.Get()
			switch k {
			case passphraseActionEnable:
				if next == "" {
					errMsg.Set(locales.SettingsSecurityPassphraseEmpty(cx))
					return
				}
				if next != conf {
					errMsg.Set(locales.SettingsSecurityPassphraseMismatch(cx))
					return
				}
			case passphraseActionChange:
				if cur == "" || next == "" {
					errMsg.Set(locales.SettingsSecurityPassphraseEmpty(cx))
					return
				}
				if next != conf {
					errMsg.Set(locales.SettingsSecurityPassphraseMismatch(cx))
					return
				}
			case passphraseActionDisable:
				if cur == "" {
					errMsg.Set(locales.SettingsSecurityPassphraseEmpty(cx))
					return
				}
			}
			busy.Set(true)
			errMsg.Set("")
			go func() {
				var err error
				switch k {
				case passphraseActionEnable:
					err = mgr.EnablePassphrase(context.Background(), next)
				case passphraseActionChange:
					err = mgr.ChangePassphrase(context.Background(), cur, next)
				case passphraseActionDisable:
					err = mgr.DisablePassphrase(context.Background(), cur)
				}
				cx.Post(func() {
					busy.Set(false)
					switch {
					case err == nil:
						closeDialog()
						switch k {
						case passphraseActionEnable:
							a.showToast(locales.SettingsSecurityPassphraseEnabledToast(cx))
						case passphraseActionChange:
							a.showToast(locales.SettingsSecurityPassphraseChangedToast(cx))
						case passphraseActionDisable:
							a.showToast(locales.SettingsSecurityPassphraseDisabledToast(cx))
						}
					case errors.Is(err, keywrap.ErrWrongPassphrase):
						errMsg.Set(locales.SettingsSecurityPassphraseWrong(cx))
					case errors.Is(err, custody.ErrDatabaseEncryptionUnavailable):
						errMsg.Set(locales.SettingsSecurityLocalEncryptionErrStorage(cx))
					case errors.Is(err, matrix.ErrLockedAccountsPresent):
						errMsg.Set(locales.SettingsSecurityLocalEncryptionLocked(cx))
					default:
						errMsg.Set(locales.SettingsSecurityPassphraseErrGeneric(cx))
					}
				})
			}()
		}
		textStyle := func() core.Style {
			return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
		}
		status := core.View{Style: core.Style{MinHeight: core.Pt(uiPt(36)), JustifyContent: core.JustifyCenter}, Children: []core.Node{
			core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)}, Children: []core.Node{
					nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
					core.Text{ContentFunc: func() string {
						switch kind() {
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
				}, Else: func(*core.Scope) core.Node { return a.inlineError(errMsg) }}
			}},
		}}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string {
				switch kind() {
				case passphraseActionChange:
					return locales.SettingsSecurityPassphraseChangeTitle(cx)
				case passphraseActionDisable:
					return locales.SettingsSecurityPassphraseDisableTitle(cx)
				default:
					return locales.SettingsSecurityPassphraseSetupTitle(cx)
				}
			},
			Width: uiPt(420),
			Body: []core.Node{core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{ContentFunc: func() string {
						switch kind() {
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
						switch kind() {
						case passphraseActionEnable:
							fields = []core.Node{
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseField(cx) }, nil, pass, true, submit), "passphrase-new"),
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseConfirm(cx) }, nil, confirm, true, submit), "passphrase-confirm"),
							}
						case passphraseActionChange:
							fields = []core.Node{
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseCurrent(cx) }, nil, current, true, submit), "passphrase-current"),
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseNew(cx) }, nil, pass, true, submit), "passphrase-new"),
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseConfirm(cx) }, nil, confirm, true, submit), "passphrase-confirm"),
							}
						case passphraseActionDisable:
							fields = []core.Node{
								withTestID(a.adwEntryRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseCurrent(cx) }, nil, current, true, submit), "passphrase-current"),
							}
						default:
							return core.Group{}
						}
						return a.adwBoxedList(cx, fields...)
					}),
					status,
				},
			}},
			Footer: []core.Node{
				a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, busy.Get, closeDialog),
				core.Show{
					When: func() bool { return kind() == passphraseActionDisable },
					Then: func(cx *core.Scope) core.Node {
						return withTestID(a.adwCompactButtonBusy(cx, func() string { return locales.SettingsSecurityPassphraseDisableAction(cx) }, adwButtonRegular, disabled, busy.Get, submit), "passphrase-submit")
					},
					Else: func(cx *core.Scope) core.Node {
						return withTestID(a.adwCompactButtonBusy(cx, func() string {
							if kind() == passphraseActionChange {
								return locales.SettingsSecurityPassphraseChangeAction(cx)
							}
							return locales.SettingsSecurityPassphraseSetupAction(cx)
						}, adwButtonSuggested, disabled, busy.Get, submit), "passphrase-submit")
					},
				},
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
		var reqSeq uint64

		isImport := func() bool { return current().Import }
		closeDialog := func() {
			reqSeq++
			dismiss()
		}
		fail := func(err error) {
			busy.Set(false)
			errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
		}

		exportKeys := func(seq uint64, passphrase string) {
			data, err := a.matrix.Trust().ExportRoomKeys(context.Background(), passphrase)
			cx.Post(func() {
				if seq != reqSeq {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				cx.SaveFile(core.SaveOptions{Name: roomKeysFileName, MIME: "text/plain", Data: data}, func(saved bool, path string, err error) {
					if seq != reqSeq {
						return
					}
					switch {
					case err != nil:
						fail(err)
					case saved:
						closeDialog()
						a.showToast(locales.DlSavedToast(cx, savedToastName(path, roomKeysFileName)))
					default:
						busy.Set(false)
					}
				})
			})
		}
		importKeys := func(seq uint64, passphrase string, file core.File) {
			var imported, total int
			data, err := os.ReadFile(file.Path)
			if err == nil {
				imported, total, err = a.matrix.Trust().ImportRoomKeys(context.Background(), passphrase, data)
			}
			cx.Post(func() {
				if seq != reqSeq {
					return
				}
				if err != nil {
					fail(err)
					return
				}
				closeDialog()
				a.showToast(locales.RoomKeysImported(cx, strconv.Itoa(imported), total))
			})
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
			case a.matrix == nil:
				return
			}
			reqSeq++
			seq := reqSeq
			busy.Set(true)
			errMsg.Set("")
			if t.Import {
				go importKeys(seq, p, t.File)
			} else {
				go exportKeys(seq, p)
			}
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
